package tunnel

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// DefaultImage is the cloudflared image the Hub runs, pinned by digest.
const DefaultImage = "cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254"

// metricsPort is where cloudflared serves /ready, which answers 200 once
// it has a connection to Cloudflare and 503 until then.
const metricsPort = 2000

// DockerConnector runs cloudflared as a container next to the platform's,
// on the platform's network, where it reaches Caddy and the Hub reaches
// its /ready endpoint. It has no published port: a tunnel only connects
// out.
type DockerConnector struct {
	cli      *client.Client
	instance string
	image    string
	network  string
	probe    *http.Client
}

// NewDockerConnector returns a Connector for the platform named instance,
// running image on the Docker network named network. It talks to the
// Docker engine named by the usual DOCKER_* environment variables.
func NewDockerConnector(instance, image, network string) (*DockerConnector, error) {
	if instance == "" || image == "" || network == "" {
		return nil, errors.New("tunnel: the platform's instance, cloudflared image and network must be set")
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("tunnel: docker: %w", err)
	}
	return &DockerConnector{cli: cli, instance: instance, image: image, network: network, probe: &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, DisableKeepAlives: true},
	}}, nil
}

// Close releases the Docker client.
func (d *DockerConnector) Close() error { return d.cli.Close() }

// name is the cloudflared container's name, which the Hub also reaches it
// by on the platform's network.
func (d *DockerConnector) name() string { return d.instance + "-cloudflared" }

// Start implements Connector.
func (d *DockerConnector) Start(ctx context.Context, token string) error {
	if err := d.Stop(ctx); err != nil {
		return err
	}
	if _, err := d.cli.ImageInspect(ctx, d.image); err != nil {
		pull, err := d.cli.ImagePull(ctx, d.image, client.ImagePullOptions{})
		if err == nil {
			err = pull.Wait(ctx)
			pull.Close()
		}
		if err != nil {
			return fmt.Errorf("tunnel: pulling %s: %w", d.image, err)
		}
	}
	c, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: d.name(),
		Config: &container.Config{
			Image: d.image,
			// The Hub's updates own cloudflared's version, so it must not
			// update itself. Flags go before run: they are tunnel options.
			Cmd: []string{"tunnel", "--no-autoupdate", "--metrics", "0.0.0.0:" + strconv.Itoa(metricsPort), "run"},
			// In the environment rather than the command line, which shows
			// in process lists. Only root on the Core can inspect it.
			Env: []string{"TUNNEL_TOKEN=" + token},
			// The instance label lets the platform's tooling find (and
			// clean up) it; the Hub's clean-up of App containers leaves alone what has no App label.
			Labels: map[string]string{"ollinone.instance": d.instance, "ollinone.platform": "cloudflared",
				tokenLabel: tokenFingerprint(token)},
		},
		HostConfig: &container.HostConfig{
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			ReadonlyRootfs: true,
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			LogConfig:      container.LogConfig{Type: "local", Config: map[string]string{"max-size": "10m"}},
			NetworkMode:    container.NetworkMode(d.network),
		},
	})
	if err != nil {
		return fmt.Errorf("tunnel: creating cloudflared: %w", err)
	}
	if _, err := d.cli.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("tunnel: starting cloudflared: %w", err)
	}
	return nil
}

// tokenLabel labels cloudflared with a fingerprint of its token, so the
// Hub can tell a cloudflared run with another token (one a change was
// checking when the Hub stopped) from the saved one's.
const tokenLabel = "ollinone.tunnel-token"

// tokenFingerprint is a SHA-256 of token: it tells tokens apart without
// giving one away.
func tokenFingerprint(token string) string {
	return hex.EncodeToString(hash(token))
}

// Running implements Connector. A cloudflared of another image than the
// Hub's (one a Hub before an update started), or run with another token,
// does not count.
func (d *DockerConnector) Running(ctx context.Context, token string) (bool, error) {
	res, err := d.cli.ContainerInspect(ctx, d.name(), client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("tunnel: docker: %w", err)
	}
	c := res.Container
	if c.Config == nil || c.Config.Image != d.image || c.Config.Labels[tokenLabel] != tokenFingerprint(token) {
		return false, nil
	}
	return c.State != nil && (c.State.Running || c.State.Restarting), nil
}

// Ready implements Connector.
func (d *DockerConnector) Ready(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+net.JoinHostPort(d.name(), strconv.Itoa(metricsPort))+"/ready", nil)
	if err != nil {
		return false
	}
	resp, err := d.probe.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Logs implements Connector.
func (d *DockerConnector) Logs(ctx context.Context, lines int) []string {
	rc, err := d.cli.ContainerLogs(ctx, d.name(), client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(lines),
	})
	if err != nil {
		return nil
	}
	defer rc.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, rc); err != nil {
		return nil
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// Stop implements Connector.
func (d *DockerConnector) Stop(ctx context.Context) error {
	_, err := d.cli.ContainerRemove(ctx, d.name(), client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("tunnel: removing cloudflared: %w", err)
	}
	return nil
}
