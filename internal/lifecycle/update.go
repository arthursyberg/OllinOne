package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/arthursyberg/OllinOne/internal/notices"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Moving an installed App to another version of it: the containers of
// one version are replaced by those of the other, on the same App Data,
// with the same settings and sign-in client. Deciding which version, and
// backing up first, is the caller's (see internal/appupdates).

// Manifest returns the manifest of the version of the App that is
// installed, or nil when the Hub did not keep it (an App installed before
// it did).
func (l *Lifecycle) Manifest(ctx context.Context, appID string) (*apppackage.Manifest, error) {
	var raw *string
	err := l.db.QueryRow(ctx, `SELECT manifest FROM apps WHERE id = $1 AND state = 'installed'`, appID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotInstalled
	}
	if err != nil || raw == nil {
		return nil, err
	}
	return ParseManifest(*raw)
}

// FormatManifest writes a manifest as the Hub keeps it.
func FormatManifest(m *apppackage.Manifest) (string, error) {
	b, err := yaml.Marshal(m)
	return string(b), err
}

// PullImages fetches the images of version m, so that replacing the App
// with it later does not wait on the network.
func (l *Lifecycle) PullImages(ctx context.Context, m *apppackage.Manifest) error {
	for _, img := range m.Images {
		if err := l.docker.ensureImage(ctx, img.Image); err != nil {
			return err
		}
	}
	return nil
}

// ParseManifest reads a manifest as the Hub keeps it.
func ParseManifest(raw string) (*apppackage.Manifest, error) {
	var m apppackage.Manifest
	if err := yaml.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("lifecycle: reading a kept manifest: %w", err)
	}
	return &m, nil
}

// Replace moves the installed App to the version m describes, which must
// already have passed the checker. Before anything changes, it refuses a
// version whose settings cannot be filled in, that needs what the Hub
// cannot give, that wants an address another App has, or (unless while is
// set) whose data version is lower than the App Data's; then it fetches
// the new images.
//
// It then stops the App, runs while (if not nil) on its stopped App Data,
// gives the App Data anything new the version needs, replaces the
// containers, and waits until the App answers its health check, unless an
// Admin had stopped it. Settings the App had keep their values; new ones
// take their defaults.
//
// changed reports whether the App was touched: when it is false, the old
// version still runs as before. After a failure with changed true, the
// App runs (or fails to run) the new version on whatever its App Data now
// holds. It carries on even if ctx is cancelled once it starts.
func (l *Lifecycle) Replace(ctx context.Context, appID string, m *apppackage.Manifest, while func(context.Context) error) (changed bool, err error) {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	a, err := l.installed(ctx, appID)
	if err != nil {
		return false, err
	}
	if m.ID != appID {
		return false, fmt.Errorf("lifecycle: the package is for %s, not %s", m.ID, appID)
	}
	if err := l.data.Check(m.Needs); err != nil {
		return false, err
	}
	if while == nil {
		if err := l.data.CheckDataVersion(ctx, appID, m.DataVersion); err != nil {
			return false, err
		}
	}
	settings, err := l.keptSettings(ctx, appID, m)
	if err != nil {
		return false, err
	}
	host := m.Web.Address + "." + l.cfg.AppDomain
	var taken bool
	if err := l.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM apps WHERE host = $1 AND id <> $2)`, host, appID).Scan(&taken); err != nil {
		return false, err
	}
	if taken {
		return false, ErrAddressTaken
	}
	if err := l.PullImages(ctx, m); err != nil {
		return false, err
	}
	manifest, err := FormatManifest(m)
	if err != nil {
		return false, err
	}

	// From here on the App changes. Recorded as stopped first, so Watch
	// does not take the pause for a problem.
	if err := l.setStopped(ctx, appID, true); err != nil {
		return false, err
	}
	if err := l.docker.stopApp(ctx, appID); err != nil {
		return false, errors.Join(err, l.docker.startApp(ctx, appID), l.setStopped(ctx, appID, a.stopped))
	}
	var errs []error
	if while != nil {
		// Whatever while did, the App comes back on what is there now.
		if err := while(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := l.swap(ctx, a, m, host, settings, manifest); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, l.setStopped(ctx, appID, a.stopped))
	if while != nil {
		// A restore may bring back data of Users deleted since.
		errs = append(errs, l.replay(ctx, appID))
	}
	return true, errors.Join(errs...)
}

// swap replaces the stopped App's containers and route with those of m,
// starts it unless an Admin had stopped it, and waits until it is healthy.
func (l *Lifecycle) swap(ctx context.Context, a installedApp, m *apppackage.Manifest, host string, settings []apppackage.SettingValue, manifest string) error {
	data, err := l.data.Provision(ctx, m.ID, m.Needs)
	if err != nil {
		return err
	}
	if err := l.data.Keep(ctx, m.ID); err != nil {
		return err
	}
	env := append(data.Env, "OLLINONE_APP_URL="+l.appURL(host))
	for _, s := range settings {
		env = append(env, s.Key+"="+s.Value)
	}
	// Registering again keeps the client's tokens, so Users and phones
	// stay signed in; only its secret is new.
	creds, err := l.clients.Register(ctx, m.ID, l.redirectURIs(host, m.OIDC.RedirectPaths))
	if err != nil {
		return err
	}
	env = append(env,
		"OLLINONE_OIDC_ISSUER="+creds.Issuer,
		"OLLINONE_OIDC_CLIENT_ID="+creds.ClientID,
		"OLLINONE_OIDC_CLIENT_SECRET="+creds.ClientSecret,
		"OLLINONE_OIDC_DISCOVERY_URL="+l.clients.InternalDiscoveryURL(),
	)
	if l.cfg.Notices != nil {
		env = append(env, notices.KeyEnv+"="+l.cfg.Notices.PublicKey())
	}

	if err := l.docker.removeApp(ctx, m.ID); err != nil {
		return err
	}
	upstream := net.JoinHostPort(l.docker.containerName(m.ID, webImage(m).Name), fmt.Sprint(m.Web.Port))
	if _, err := l.db.Exec(ctx, `UPDATE apps SET version = $2, name = $3, host = $4, upstream = $5,
		health_check = $6, sister_app = $7, notice_endpoint = $8, manifest = $9 WHERE id = $1`,
		m.ID, m.Version, m.Name, host, upstream, m.Web.HealthCheck, m.SisterApp, m.Notices.Endpoint, manifest); err != nil {
		return err
	}
	createErr := l.docker.createApp(ctx, m, env, data.Volumes, l.caddyAliases())
	// Once it has started, the version may have moved the data on.
	if err := l.data.RaiseDataVersion(ctx, m.ID, m.DataVersion); err != nil {
		return errors.Join(createErr, err)
	}
	if createErr != nil {
		return createErr
	}
	if err := l.syncRoutes(ctx, ""); err != nil {
		return err
	}
	if a.stopped {
		return l.docker.stopApp(ctx, m.ID)
	}
	return l.waitHealthy(ctx, m, host)
}

// keptSettings returns what the App receives for the settings m declares:
// the values it has for those it had, and the defaults of new ones. A new
// required setting without a default is a *SettingsError.
func (l *Lifecycle) keptSettings(ctx context.Context, appID string, m *apppackage.Manifest) ([]apppackage.SettingValue, error) {
	rows, err := l.db.Query(ctx, `SELECT key, value, sealed FROM app_settings WHERE app_id = $1`, appID)
	if err != nil {
		return nil, err
	}
	saved := map[string]string{}
	var key string
	var value *string
	var sealed []byte
	if _, err := pgx.ForEachRow(rows, []any{&key, &value, &sealed}, func() error {
		if value != nil {
			saved[key] = *value
			return nil
		}
		v, err := l.secrets.OpenSetting(appID, key, sealed)
		saved[key] = v
		return err
	}); err != nil {
		return nil, err
	}
	var fresh []apppackage.Setting
	for _, s := range m.Settings {
		if _, ok := saved[s.Key]; !ok {
			fresh = append(fresh, s)
		}
	}
	defaults, problems := apppackage.ResolveSettings(fresh, nil)
	if len(problems) > 0 {
		return nil, &SettingsError{Problems: problems}
	}
	byKey := map[string]apppackage.SettingValue{}
	for _, d := range defaults {
		byKey[d.Key] = d
	}
	var out []apppackage.SettingValue
	for _, s := range m.Settings {
		if v, ok := saved[s.Key]; ok {
			out = append(out, apppackage.SettingValue{Key: s.Key, Value: v, Secret: s.Type == "secret"})
		} else if d, ok := byKey[s.Key]; ok {
			out = append(out, d)
		}
	}
	return out, nil
}
