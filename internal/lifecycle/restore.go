package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/arthursyberg/OllinOne/internal/notices"
	"github.com/arthursyberg/OllinOne/internal/platform"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// ErrInstalling means the App is being installed, so its App Data cannot
// be restored now.
var ErrInstalling = errors.New("lifecycle: the App is being installed")

// RestoreData runs restore, which puts back the App's App Data from a
// backup, while nothing uses that data. An installed App is stopped
// first; afterwards its App Data is opened again with the secrets restore
// left (database passwords included), its containers are given those
// secrets, and it is started again unless an Admin had stopped it. The
// App Data of an Uninstalled App stays closed until it is installed.
// dataVersion is the data version of what restore puts back, or 0 if
// unknown: data newer than the installed version can read is refused
// with a *provisioner.DataTooNewError before anything changes.
// Every restore ends by replaying the deleted-User list to the App.
func (l *Lifecycle) RestoreData(ctx context.Context, appID string, dataVersion apppackage.DataVersion, restore func(context.Context) error) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	var state string
	err := l.db.QueryRow(ctx, `SELECT state FROM apps WHERE id = $1`, appID).Scan(&state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Uninstalled: nothing runs on its kept App Data. Deleted Users'
		// notices wait for it to be installed again.
		return errors.Join(restore(ctx), l.replay(ctx, appID))
	case err != nil:
		return err
	case state == "installing":
		return ErrInstalling
	case state != "installed":
		return fmt.Errorf("lifecycle: the App is %s", state)
	}
	a, err := l.installed(ctx, appID)
	if err != nil {
		return err
	}
	if m, err := l.Manifest(ctx, appID); err != nil {
		return err
	} else if m != nil && dataVersion > m.DataVersion {
		return &provisioner.DataTooNewError{Kept: dataVersion, Wanted: m.DataVersion}
	}
	// Recorded as stopped first, so Watch does not take the pause for a
	// problem.
	if err := l.setStopped(ctx, appID, true); err != nil {
		return err
	}
	if err := l.docker.stopApp(ctx, appID); err != nil {
		return errors.Join(err, l.setStopped(ctx, appID, a.stopped))
	}
	restoreErr := restore(ctx)

	// Whatever restore did, bring the App back on what is there now.
	var errs []error
	if restoreErr != nil {
		errs = append(errs, restoreErr)
	}
	env, err := l.data.Reopen(ctx, appID)
	if err == nil {
		err = l.docker.applyEnv(ctx, appID, env)
	}
	if err != nil {
		errs = append(errs, fmt.Errorf("lifecycle: reopening the App's data: %w", err))
	}
	if !a.stopped {
		if err := l.docker.startApp(ctx, appID); err != nil {
			errs = append(errs, err)
		} else if err := l.waitHealthyAgain(ctx, a); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, l.setStopped(ctx, appID, a.stopped))
	if err := l.replay(ctx, appID); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// replay has the App erase every deleted User again, since the backup may
// predate their deletion. A notice the App does not confirm now stays
// queued and is retried like any other, so that alone does not fail the
// restore: the Admin sees it among the User Deletions.
func (l *Lifecycle) replay(ctx context.Context, appID string) error {
	if l.cfg.Notices == nil {
		return nil
	}
	err := l.cfg.Notices.Replay(ctx, appID)
	if errors.Is(err, notices.ErrUnconfirmed) {
		l.log.Warn("the App has not yet confirmed User Deletions after a restore; retrying", "app", appID, "err", err)
		return nil
	}
	return err
}

// waitHealthyAgain waits until an installed App answers its health check
// through its route, as after an install.
func (l *Lifecycle) waitHealthyAgain(ctx context.Context, a installedApp) error {
	if a.healthCheck == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, l.cfg.StartTimeout)
	defer cancel()
	for {
		last := l.checkHealth(ctx, a.host, a.healthCheck)
		if last == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("lifecycle: the App did not pass its health check %s within %s (last: %s)",
				a.healthCheck, l.cfg.StartTimeout, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// applyEnv makes the App's stopped containers receive env: each one whose
// environment differs in any of env's variables is created again, the
// same in every other way, with those values. The others are left alone.
func (e *engine) applyEnv(ctx context.Context, appID string, env []string) error {
	cs, err := e.appContainers(ctx, appID)
	if err != nil {
		return err
	}
	for _, c := range cs {
		res, err := e.cli.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if err != nil {
			return fmt.Errorf("lifecycle: container %s: %w", c.Name, err)
		}
		in := res.Container
		merged, changed := mergeEnv(in.Config.Env, env)
		if !changed {
			continue
		}
		cfg := *in.Config
		cfg.Env = merged
		cfg.Labels, _ = platform.AppLabels(in.Config.Labels, e.instance, appID)
		endpoints := map[string]*network.EndpointSettings{}
		if in.NetworkSettings != nil {
			for name, ep := range in.NetworkSettings.Networks {
				endpoints[name] = &network.EndpointSettings{Aliases: ep.Aliases}
			}
		}
		name := strings.TrimPrefix(in.Name, "/")
		if _, err := e.cli.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
			return fmt.Errorf("lifecycle: container %s: %w", c.Name, err)
		}
		if _, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
			Name:             name,
			Config:           &cfg,
			HostConfig:       in.HostConfig,
			NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: endpoints},
		}); err != nil {
			return fmt.Errorf("lifecycle: creating container %s again: %w", c.Name, err)
		}
	}
	return nil
}

// mergeEnv returns have with every variable of set given set's value, and
// whether that changed anything.
func mergeEnv(have, set []string) ([]string, bool) {
	want := map[string]string{}
	for _, kv := range set {
		k, _, _ := strings.Cut(kv, "=")
		want[k] = kv
	}
	out := make([]string, 0, len(have))
	changed := false
	seen := map[string]bool{}
	for _, kv := range have {
		k, _, _ := strings.Cut(kv, "=")
		if w, ok := want[k]; ok {
			seen[k] = true
			if w != kv {
				changed = true
			}
			out = append(out, w)
			continue
		}
		out = append(out, kv)
	}
	for _, kv := range set {
		k, _, _ := strings.Cut(kv, "=")
		if !seen[k] {
			seen[k] = true
			out = append(out, kv)
			changed = true
		}
	}
	return out, changed
}

// InstalledApps lists the installed Apps by id.
func (l *Lifecycle) InstalledApps(ctx context.Context) ([]string, error) {
	rows, err := l.db.Query(ctx, `SELECT id FROM apps WHERE state = 'installed' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Rebuild brings an App back on a fresh Core, after a whole-Hub restore
// put back the Hub's state but none of the App's containers: it runs
// restore, which puts back the App's App Data, then provisions that App
// Data again, makes the App's containers from the package it had, with the
// settings it had, gives it its route and starts it (unless an Admin had
// stopped it), and waits until it is healthy. Its sign-in client keeps its
// tokens, so Users and phones stay signed in. The App Data of an
// Uninstalled App is only restored. Either way the deleted-User list is
// replayed to the App.
func (l *Lifecycle) Rebuild(ctx context.Context, appID string, _ apppackage.DataVersion, restore func(context.Context) error) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	var state string
	err := l.db.QueryRow(ctx, `SELECT state FROM apps WHERE id = $1`, appID).Scan(&state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errors.Join(restore(ctx), l.replay(ctx, appID))
	case err != nil:
		return err
	case state != "installed":
		return fmt.Errorf("lifecycle: the App is %s", state)
	}
	a, err := l.installed(ctx, appID)
	if err != nil {
		return err
	}
	m, err := l.Manifest(ctx, appID)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("lifecycle: the Hub kept no package of %s to install it again from", appID)
	}
	settings, err := l.keptSettings(ctx, appID, m)
	if err != nil {
		return err
	}
	manifest, err := FormatManifest(m)
	if err != nil {
		return err
	}
	if err := l.PullImages(ctx, m); err != nil {
		return err
	}
	if err := restore(ctx); err != nil {
		return err
	}
	host := m.Web.Address + "." + l.cfg.AppDomain
	return errors.Join(l.swap(ctx, a, m, host, settings, manifest), l.replay(ctx, appID))
}
