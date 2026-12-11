package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/arthursyberg/OllinOne/internal/platform"
)

// readdressApp makes Caddy answer to exactly caddyAliases on the App's
// network, and gives every container of the App the environment
// variables in set and the labels of an App's container (older Hubs let
// through those of its image). Docker cannot change either on a container,
// so one that differs is recreated from its own configuration, with the
// same volumes, and started again unless it was stopped. Containers that
// already match are left alone. It reports whether it recreated a
// container.
func (e *engine) readdressApp(ctx context.Context, appID string, caddyAliases []string, set map[string]string) (bool, error) {
	netName, err := e.appNetwork(ctx, appID)
	if err != nil {
		return false, err
	}
	caddy, err := e.platformContainer(ctx, "caddy")
	if err != nil {
		return false, err
	}
	in, err := e.cli.ContainerInspect(ctx, caddy, client.ContainerInspectOptions{})
	if err != nil {
		return false, fmt.Errorf("lifecycle: docker: %w", err)
	}
	var have []string
	if in.Container.NetworkSettings != nil {
		if ep := in.Container.NetworkSettings.Networks[netName]; ep != nil {
			have = ep.Aliases
		}
	}
	if !sameAliases(have, caddyAliases, in.Container.ID) {
		if _, err := e.cli.NetworkDisconnect(ctx, netName, client.NetworkDisconnectOptions{Container: caddy, Force: true}); err != nil {
			return false, fmt.Errorf("lifecycle: taking Caddy off the App's network: %w", err)
		}
		if _, err := e.cli.NetworkConnect(ctx, netName, client.NetworkConnectOptions{
			Container:      caddy,
			EndpointConfig: &network.EndpointSettings{Aliases: caddyAliases, GwPriority: -1},
		}); err != nil {
			return false, fmt.Errorf("lifecycle: joining Caddy to the App's network: %w", err)
		}
	}

	cs, err := e.appContainers(ctx, appID)
	if err != nil {
		return false, err
	}
	recreated := false
	for _, c := range cs {
		changed, err := e.setEnv(ctx, appID, c.ID, netName, set)
		if err != nil {
			return recreated, fmt.Errorf("lifecycle: container %s: %w", c.Name, err)
		}
		recreated = recreated || changed
	}
	return recreated, nil
}

// sameAliases reports whether have is exactly want, leaving out the
// container's own short id, which Docker may list among its aliases.
func sameAliases(have, want []string, containerID string) bool {
	for _, a := range want {
		if !slices.Contains(have, a) {
			return false
		}
	}
	for _, a := range have {
		if !slices.Contains(want, a) && !strings.HasPrefix(containerID, a) {
			return false
		}
	}
	return true
}

// setEnv recreates the App's container with the variables in set and an
// App container's labels, unless it already has them. It reports whether
// it recreated it. The old container is set aside under another name until
// the new one has started, and comes back if the new one cannot be made,
// so a failure never leaves the App without its container.
func (e *engine) setEnv(ctx context.Context, appID, id, netName string, set map[string]string) (bool, error) {
	in, err := e.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return false, err
	}
	c := in.Container
	if c.Config == nil || c.HostConfig == nil {
		return false, fmt.Errorf("docker gave no configuration")
	}
	env, newEnv := withEnv(c.Config.Env, set)
	labels, newLabels := platform.AppLabels(c.Config.Labels, e.instance, appID)
	if !newEnv && !newLabels {
		return false, nil
	}
	cfg := *c.Config
	cfg.Env, cfg.Labels = env, labels
	name := strings.TrimPrefix(c.Name, "/")
	wasRunning := c.State != nil && (c.State.Running || c.State.Restarting)
	if _, err := e.cli.ContainerStop(ctx, id, client.ContainerStopOptions{}); err != nil {
		return false, err
	}
	aside := name + "-readdressing"
	if _, err := e.cli.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: aside}); err != nil {
		return false, e.restore(ctx, id, name, wasRunning, err)
	}
	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:       name,
		Config:     &cfg,
		HostConfig: c.HostConfig,
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			netName: {Aliases: []string{cfg.Hostname}},
		}},
	})
	if err == nil && wasRunning {
		_, err = e.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{})
	}
	if err != nil {
		if created.ID != "" {
			_, _ = e.cli.ContainerRemove(ctx, created.ID, client.ContainerRemoveOptions{Force: true})
		}
		return false, e.restore(ctx, id, name, wasRunning, err)
	}
	if _, err := e.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil {
		return true, err
	}
	return true, nil
}

// restore puts a container set aside by setEnv back as it was, and
// returns cause with whatever went wrong doing so.
func (e *engine) restore(ctx context.Context, id, name string, start bool, cause error) error {
	errs := []error{cause}
	if _, err := e.cli.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: name}); err != nil {
		errs = append(errs, err)
	}
	if start {
		if _, err := e.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// withEnv returns env with each variable in set given its value, and
// whether anything changed.
func withEnv(env []string, set map[string]string) ([]string, bool) {
	out := make([]string, 0, len(env)+len(set))
	done := map[string]bool{}
	changed := false
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if want, ok := set[k]; ok {
			done[k] = true
			if v != want {
				changed = true
			}
			out = append(out, k+"="+want)
			continue
		}
		out = append(out, kv)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, k+"="+set[k])
		changed = true
	}
	return out, changed
}
