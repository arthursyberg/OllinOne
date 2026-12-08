package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Labels on every Docker object the Hub creates for an App.
const (
	labelInstance = "ollinone.instance"
	labelApp      = "ollinone.app"
)

// Names Apps reach the database servers by on their own network.
const (
	postgresAlias = "postgres"
	redisAlias    = "redis"
)

// appOOMScoreAdj makes App processes the kernel's first choice to kill
// when the machine runs out of memory (the range is -1000 to 1000).
const appOOMScoreAdj = 500

// engine is the Docker engine, seen as App Lifecycle needs it.
type engine struct {
	cli      *client.Client
	instance string
	// hubName is the Hub's name, given to Caddy on every App's network.
	hubName string
}

func newEngine(instance, hubName string) (*engine, error) {
	if instance == "" {
		return nil, errors.New("lifecycle: the platform's instance name is not set")
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("lifecycle: docker: %w", err)
	}
	return &engine{cli: cli, instance: instance, hubName: hubName}, nil
}

func (e *engine) Close() error { return e.cli.Close() }

// slug is an App id as used in Docker object names (no dots, which
// Docker's DNS would take for domain separators).
func slug(appID string) string { return strings.ReplaceAll(appID, ".", "-") }

func (e *engine) networkName(appID string) string {
	return e.instance + "-app-" + slug(appID)
}

func (e *engine) containerName(appID, image string) string {
	return e.instance + "-app-" + slug(appID) + "-" + image
}

func (e *engine) labels(appID string) map[string]string {
	return map[string]string{labelInstance: e.instance, labelApp: appID}
}

// ensureImage pulls ref (pinned by digest) unless the engine has it.
func (e *engine) ensureImage(ctx context.Context, ref string) error {
	if _, err := e.cli.ImageInspect(ctx, ref); err == nil {
		return nil
	}
	pull, err := e.cli.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err == nil {
		err = pull.Wait(ctx)
		pull.Close()
	}
	if err != nil {
		return fmt.Errorf("lifecycle: pulling %s: %w", ref, err)
	}
	return nil
}

// platformContainer finds a container of this Hub's platform by its
// Compose service name.
func (e *engine) platformContainer(ctx context.Context, service string) (string, error) {
	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).
		Add("label", "com.docker.compose.project="+e.instance).
		Add("label", "com.docker.compose.service="+service)})
	if err != nil {
		return "", err
	}
	if len(res.Items) == 0 {
		return "", fmt.Errorf("lifecycle: the platform's %s container is not running", service)
	}
	return res.Items[0].ID, nil
}

// createApp creates the App's network, joins Caddy and the database
// servers the App needs to it, and creates and starts the App's
// containers, with each storage area mounted from the volume volumes names
// for it. The caller undoes a failure with removeApp.
func (e *engine) createApp(ctx context.Context, m *apppackage.Manifest, env []string, volumes map[string]string) error {
	caddy, err := e.platformContainer(ctx, "caddy")
	if err != nil {
		return err
	}
	// Each database server the App needs, by Compose service, with the
	// name the App reaches it by.
	servers := map[string]string{}
	for _, d := range m.Needs.Databases {
		switch d.Engine {
		case "postgres":
			servers["postgres"] = postgresAlias
		case "redis":
			servers["valkey"] = redisAlias
		}
	}
	serverIDs := map[string]string{}
	for service := range servers {
		if serverIDs[service], err = e.platformContainer(ctx, service); err != nil {
			return err
		}
	}
	netName := e.networkName(m.ID)
	nw, err := e.cli.NetworkCreate(ctx, netName, client.NetworkCreateOptions{
		Driver: "bridge",
		Labels: e.labels(m.ID),
	})
	if err != nil {
		return fmt.Errorf("lifecycle: creating the App's network: %w", err)
	}
	// A negative gateway priority keeps Caddy's and PostgreSQL's default
	// route on the platform network: were the App's network to take it
	// over, connections through Caddy's published ports would break.
	// On the App's network Caddy answers to the Hub's name, so the App's
	// server reaches the Hub's OIDC endpoints the way browsers do.
	var caddyAliases []string
	if e.hubName != "" && net.ParseIP(e.hubName) == nil {
		caddyAliases = []string{e.hubName}
	}
	if _, err := e.cli.NetworkConnect(ctx, nw.ID, client.NetworkConnectOptions{
		Container:      caddy,
		EndpointConfig: &network.EndpointSettings{Aliases: caddyAliases, GwPriority: -1},
	}); err != nil {
		return fmt.Errorf("lifecycle: joining Caddy to the App's network: %w", err)
	}
	for service, alias := range servers {
		if _, err := e.cli.NetworkConnect(ctx, nw.ID, client.NetworkConnectOptions{
			Container:      serverIDs[service],
			EndpointConfig: &network.EndpointSettings{Aliases: []string{alias}, GwPriority: -1},
		}); err != nil {
			return fmt.Errorf("lifecycle: joining %s to the App's network: %w", service, err)
		}
	}

	pids := int64(1024)
	for _, img := range m.Images {
		name := e.containerName(m.ID, img.Name)
		var mounts []mount.Mount
		for _, mt := range img.Mounts {
			mounts = append(mounts, mount.Mount{Type: mount.TypeVolume, Source: volumes[mt.Storage], Target: mt.Path})
		}
		c, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
			Name: name,
			Config: &container.Config{
				Image:    img.Image,
				Hostname: img.Name,
				Env:      env,
				Labels:   e.labels(m.ID),
			},
			HostConfig: &container.HostConfig{
				// No PortBindings: Apps are reached only through Caddy.
				Privileged:     false,
				CapDrop:        []string{"ALL"},
				SecurityOpt:    []string{"no-new-privileges:true"},
				ReadonlyRootfs: true,
				Tmpfs: map[string]string{
					"/tmp": "rw,noexec,nosuid,nodev,size=64m",
					"/run": "rw,noexec,nosuid,nodev,size=16m",
				},
				RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
				Resources:     container.Resources{PidsLimit: &pids},
				// When memory runs out, the kernel kills an App's process
				// before the Hub's or its database's: a runaway App can
				// only take itself down.
				OomScoreAdj: appOOMScoreAdj,
				LogConfig:   container.LogConfig{Type: "local", Config: map[string]string{"max-size": "10m"}},
				NetworkMode: container.NetworkMode(netName),
				// Storage areas are the only writable paths besides
				// /tmp and /run.
				Mounts: mounts,
			},
			NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
				netName: {Aliases: []string{img.Name}},
			}},
		})
		if err != nil {
			return fmt.Errorf("lifecycle: creating container %s: %w", img.Name, err)
		}
		if _, err := e.cli.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
			return fmt.Errorf("lifecycle: starting container %s: %w", img.Name, err)
		}
	}
	return nil
}

// appRunning returns an error when one of the App's containers has
// stopped or restarted.
func (e *engine) appRunning(ctx context.Context, m *apppackage.Manifest) error {
	for _, img := range m.Images {
		res, err := e.cli.ContainerInspect(ctx, e.containerName(m.ID, img.Name), client.ContainerInspectOptions{})
		if err != nil {
			return fmt.Errorf("lifecycle: container %s: %w", img.Name, err)
		}
		c := res.Container
		if c.State == nil || !c.State.Running || c.State.Restarting || c.RestartCount > 0 {
			code := 0
			if c.State != nil {
				code = c.State.ExitCode
			}
			return fmt.Errorf("lifecycle: container %s stopped (exit code %d)", img.Name, code)
		}
	}
	return nil
}

// removeApp removes the App's containers and network. It is safe to
// repeat and to call on a partly created App.
func (e *engine) removeApp(ctx context.Context, appID string) error {
	return e.remove(ctx, func(labels map[string]string) bool { return labels[labelApp] == appID })
}

// removeOrphans removes this Hub's App containers and networks that
// belong to no App in keep.
func (e *engine) removeOrphans(ctx context.Context, keep map[string]bool) error {
	return e.remove(ctx, func(labels map[string]string) bool { return !keep[labels[labelApp]] })
}

func (e *engine) remove(ctx context.Context, match func(map[string]string) bool) error {
	filters := make(client.Filters).Add("label", labelInstance+"="+e.instance)
	var errs []error
	cs, err := e.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return err
	}
	for _, c := range cs.Items {
		if !match(c.Labels) {
			continue
		}
		if _, err := e.cli.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	ns, err := e.cli.NetworkList(ctx, client.NetworkListOptions{Filters: filters})
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, n := range ns.Items {
		if !match(n.Labels) {
			continue
		}
		// Caddy and the database servers stay joined until disconnected.
		info, err := e.cli.NetworkInspect(ctx, n.ID, client.NetworkInspectOptions{})
		if err == nil {
			for id := range info.Network.Containers {
				if _, err := e.cli.NetworkDisconnect(ctx, n.ID, client.NetworkDisconnectOptions{Container: id, Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
					errs = append(errs, err)
				}
			}
		}
		if _, err := e.cli.NetworkRemove(ctx, n.ID, client.NetworkRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// containerState is what App Lifecycle reads of one of an App's
// containers.
type containerState struct {
	// Name is the container's name within its App: the package's image
	// name.
	Name       string
	ID         string
	Running    bool
	Restarting bool
	// Restarts counts how often Docker restarted it after it exited since
	// it was last started.
	Restarts int
}

// appContainers returns the state of every container of the App.
func (e *engine) appContainers(ctx context.Context, appID string) ([]containerState, error) {
	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).
		Add("label", labelInstance+"="+e.instance).
		Add("label", labelApp+"="+appID)})
	if err != nil {
		return nil, fmt.Errorf("lifecycle: docker: %w", err)
	}
	out := make([]containerState, 0, len(res.Items))
	for _, item := range res.Items {
		in, err := e.cli.ContainerInspect(ctx, item.ID, client.ContainerInspectOptions{})
		if cerrdefs.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("lifecycle: docker: %w", err)
		}
		c := in.Container
		s := containerState{ID: c.ID, Restarts: c.RestartCount}
		if c.Config != nil {
			s.Name = c.Config.Hostname
		}
		if c.State != nil {
			s.Running, s.Restarting = c.State.Running, c.State.Restarting
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// stopTimeout is how long an App's container has to stop after SIGTERM.
const stopTimeout = 10

// stopApp, startApp and restartApp stop, start and restart every
// container of the App.
func (e *engine) stopApp(ctx context.Context, appID string) error {
	return e.eachContainer(ctx, appID, func(id string) error {
		t := stopTimeout
		_, err := e.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &t})
		return err
	})
}

func (e *engine) startApp(ctx context.Context, appID string) error {
	return e.eachContainer(ctx, appID, func(id string) error {
		_, err := e.cli.ContainerStart(ctx, id, client.ContainerStartOptions{})
		return err
	})
}

func (e *engine) restartApp(ctx context.Context, appID string) error {
	return e.eachContainer(ctx, appID, func(id string) error {
		t := stopTimeout
		_, err := e.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &t})
		return err
	})
}

func (e *engine) eachContainer(ctx context.Context, appID string, f func(id string) error) error {
	cs, err := e.appContainers(ctx, appID)
	if err != nil {
		return err
	}
	if len(cs) == 0 {
		return fmt.Errorf("lifecycle: the App has no containers")
	}
	var errs []error
	for _, c := range cs {
		if err := f(c.ID); err != nil {
			errs = append(errs, fmt.Errorf("lifecycle: container %s: %w", c.Name, err))
		}
	}
	return errors.Join(errs...)
}

// containerLogs returns the last tail lines each container of the App
// wrote, from both its streams.
func (e *engine) containerLogs(ctx context.Context, appID string, tail int) ([]LogLine, error) {
	cs, err := e.appContainers(ctx, appID)
	if err != nil {
		return nil, err
	}
	var lines []LogLine
	for _, c := range cs {
		rc, err := e.cli.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{
			ShowStdout: true, ShowStderr: true, Timestamps: true, Tail: strconv.Itoa(tail),
		})
		if err != nil {
			return nil, fmt.Errorf("lifecycle: logs of %s: %w", c.Name, err)
		}
		var stdout, stderr bytes.Buffer
		_, err = stdcopy.StdCopy(&stdout, &stderr, rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("lifecycle: logs of %s: %w", c.Name, err)
		}
		lines = append(lines, parseLogs(c.Name, "stdout", stdout.String())...)
		lines = append(lines, parseLogs(c.Name, "stderr", stderr.String())...)
	}
	return lines, nil
}
