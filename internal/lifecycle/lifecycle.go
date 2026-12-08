// Package lifecycle is App Lifecycle: it installs Apps from the Shop and
// keeps track of the Apps installed on the Hub.
//
// Install is transactional. Each step that creates something (the App's
// record, its databases, its network and containers, its route) registers
// how to undo it, and a failed install undoes them all in reverse order.
// A Hub stopped mid-install finds the App still "installing" on its next
// start and rolls it back then (Recover).
//
// Every App gets its own Docker network that only its containers, Caddy
// and the database servers it needs (PostgreSQL, Valkey) join. Containers run without privileges, with
// every capability dropped, no new privileges, a read-only root file
// system and no published ports: the only way in is through Caddy, at the
// App's own address under the Hub's domain.
package lifecycle

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/notices"
	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/secrets"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Config is what App Lifecycle needs to know about the platform.
type Config struct {
	// Instance names this Hub's platform: its Docker Compose project. It
	// prefixes the names of the Docker objects the Hub creates for Apps.
	Instance string
	// AppDomain is the domain Apps get their addresses under: an App
	// whose package asks for web.address "notes" is served at
	// notes.<AppDomain>.
	AppDomain string
	// CaddyHTTPS is where the Hub reaches Caddy's HTTPS port, to check an
	// App answers through its route.
	CaddyHTTPS string
	// RootCA is the Hub's root certificate, which Caddy's certificates
	// chain to.
	RootCA *x509.Certificate
	// StartTimeout bounds how long a new App may take to answer its
	// health check.
	StartTimeout time.Duration
	// HubName is the name Apps reach the Hub by, the host of the OIDC
	// issuer. On each App's network it names Caddy, so an App's server
	// reaches the Hub through the front door like a browser does.
	HubName string
	// RemoteDomain is the Admin's domain when the Hub starts with remote
	// access on (see SetRemote), and empty otherwise.
	RemoteDomain string
	// Notices delivers Core notices to Apps. Nil sends none (tests of
	// other modules).
	Notices Notices
}

// Notices is what App Lifecycle needs of Notices (internal/notices).
type Notices interface {
	// PublicKey is the key every App receives at install to verify
	// notices with.
	PublicKey() string
	// Deliver sends the App every notice it has not acknowledged, and
	// fails if any is still unacknowledged.
	Deliver(ctx context.Context, appID string) error
	// Replay queues every deleted User's notice for the App again, and
	// delivers them now if it is installed.
	Replay(ctx context.Context, appID string) error
}

// Clients registers Apps with the Hub's OpenID Connect Provider. A client
// belongs to the App's record and goes when it does.
type Clients interface {
	Register(ctx context.Context, appID string, redirectURIs []string) (oidcprovider.Credentials, error)
	Unregister(ctx context.Context, appID string) error
	// RedirectURIs and SetRedirectURIs read and change where an App's
	// client may send Users back to, as remote access is turned on or off.
	RedirectURIs(ctx context.Context, appID string) ([]string, error)
	SetRedirectURIs(ctx context.Context, appID string, redirectURIs []string) error
	// Issuer is the Provider's issuer now.
	Issuer() string
}

// App is an installed App.
type App struct {
	ID      string
	Name    string
	Version string
	Source  sources.Name
	// URL is the App's own address.
	URL string
	// SisterApp is the phone app its package declares, connected by
	// Pairing, or nil.
	SisterApp *apppackage.SisterApp
	// RemoteURL is the App's address under the Admin's own domain while
	// remote access is on, and empty otherwise.
	RemoteURL string
}

// Errors Install returns before it creates anything.
var (
	ErrAlreadyInstalled = errors.New("lifecycle: the App is already installed")
	ErrAddressTaken     = errors.New("lifecycle: another App already has this address")
	ErrNoAppDomain      = errors.New("lifecycle: the Hub has no domain to give Apps addresses under")
)

// RefusedError means the App Package failed the checker.
type RefusedError struct{ Problems []apppackage.Problem }

func (e *RefusedError) Error() string {
	return "lifecycle: the App Package was refused:\n" + apppackage.FormatProblems(e.Problems)
}

// SettingsError means the settings given at install do not suit the ones
// the App Package declares.
type SettingsError struct{ Problems []apppackage.Problem }

func (e *SettingsError) Error() string {
	return "lifecycle: the settings do not suit the App:\n" + apppackage.FormatProblems(e.Problems)
}

// Lifecycle installs and lists Apps.
type Lifecycle struct {
	cfg     Config
	db      *pgxpool.Pool
	shop    *sources.Shop
	data    *provisioner.Provisioner
	secrets *secrets.Store
	router  *router.Router
	clients Clients
	docker  *engine
	log     *slog.Logger
	probe   *http.Client

	// mu serialises installs, recovery and re-addressing, so the routes
	// pushed to Caddy always match the apps table.
	mu sync.Mutex
	// remote is the Admin's domain while remote access is on, else "".
	remote atomic.Pointer[string]
}

// New returns a Lifecycle. It talks to the Docker engine named by the
// usual DOCKER_* environment variables, seals settings of type secret
// with sec, and registers each App with the Hub's OpenID Connect Provider
// through clients.
func New(cfg Config, db *pgxpool.Pool, shop *sources.Shop, data *provisioner.Provisioner, sec *secrets.Store, rt *router.Router, clients Clients, log *slog.Logger) (*Lifecycle, error) {
	docker, err := newEngine(cfg.Instance)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if cfg.RootCA != nil {
		pool.AddCert(cfg.RootCA)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	probe := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, cfg.CaddyHTTPS)
			},
			TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	l := &Lifecycle{cfg: cfg, db: db, shop: shop, data: data, secrets: sec, router: rt, clients: clients, docker: docker, log: log, probe: probe}
	l.remote.Store(&cfg.RemoteDomain)
	return l, nil
}

// Close releases the Docker client.
func (l *Lifecycle) Close() error { return l.docker.Close() }

// List returns the installed Apps.
func (l *Lifecycle) List(ctx context.Context) ([]App, error) {
	apps, err := l.installedApps(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]App, 0, len(apps))
	for _, a := range apps {
		out = append(out, a.App)
	}
	return out, nil
}

// Install installs the App with the given id from the Shop and returns it
// once it answers its health check through its route. settings holds what
// the Admin filled in for the settings the App Package declares, as
// decoded from JSON; the App receives each as an environment variable
// named by its key. On failure nothing
// it created is left behind. Install carries on (and rolls back) even if
// ctx is cancelled after it starts, so a closed browser tab never leaves
// half an App.
func (l *Lifecycle) Install(ctx context.Context, appID string, settings map[string]any) (App, error) {
	listing, problems, err := l.shop.Check(ctx, appID)
	if err != nil {
		return App{}, err
	}
	m := listing.Manifest
	if len(problems) > 0 {
		return App{}, &RefusedError{Problems: problems}
	}
	if err := l.data.Check(m.Needs); err != nil {
		return App{}, err
	}
	// Kept App Data may come from a newer version than this one.
	if err := l.data.CheckDataVersion(ctx, m.ID, m.DataVersion); err != nil {
		return App{}, err
	}
	values, problems := apppackage.ResolveSettings(m.Settings, settings)
	if len(problems) > 0 {
		return App{}, &SettingsError{Problems: problems}
	}
	if l.cfg.AppDomain == "" {
		return App{}, ErrNoAppDomain
	}

	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	in := &install{l: l, m: m, source: listing.Source, settings: values}
	app, err := in.run(ctx)
	if err != nil {
		undoCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if uerr := in.undo(undoCtx); uerr != nil {
			l.log.Error("rolling back a failed install", "app", appID, "err", uerr)
			err = errors.Join(err, fmt.Errorf("rolling back: %w", uerr))
		}
		return App{}, err
	}
	return app, nil
}

// install is one run of Install, with the steps to undo it.
type install struct {
	l      *Lifecycle
	m      *apppackage.Manifest
	source sources.Name
	// settings are what the App receives for its declared settings.
	settings []apppackage.SettingValue
	undos    []func(context.Context) error
}

func (in *install) onUndo(f func(context.Context) error) { in.undos = append(in.undos, f) }

func (in *install) undo(ctx context.Context) error {
	var errs []error
	for i := len(in.undos) - 1; i >= 0; i-- {
		errs = append(errs, in.undos[i](ctx))
	}
	return errors.Join(errs...)
}

func (in *install) run(ctx context.Context) (App, error) {
	l, m := in.l, in.m
	host := m.Web.Address + "." + l.cfg.AppDomain
	web := webImage(m)
	upstream := net.JoinHostPort(l.docker.containerName(m.ID, web.Name), fmt.Sprint(m.Web.Port))
	manifest, err := FormatManifest(m)
	if err != nil {
		return App{}, err
	}

	_, err = l.db.Exec(ctx, `INSERT INTO apps (id, source, version, name, host, upstream, health_check, sister_app,
			notice_endpoint, manifest, state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'installing')`,
		m.ID, in.source, m.Version, m.Name, host, upstream, m.Web.HealthCheck, m.SisterApp, m.Notices.Endpoint, manifest)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "apps_host_key" {
				return App{}, ErrAddressTaken
			}
			return App{}, ErrAlreadyInstalled
		}
		return App{}, err
	}
	in.onUndo(func(ctx context.Context) error {
		// Its settings go with it.
		_, err := l.db.Exec(ctx, `DELETE FROM apps WHERE id = $1 AND state = 'installing'`, m.ID)
		return err
	})
	if err := in.saveSettings(ctx); err != nil {
		return App{}, err
	}

	for _, img := range m.Images {
		if err := l.docker.ensureImage(ctx, img.Image); err != nil {
			return App{}, err
		}
	}

	// App Data an earlier install kept is opened again below; a failed
	// reinstall shuts it again and leaves it kept.
	in.onUndo(func(ctx context.Context) error { return l.data.Release(ctx, m.ID) })
	in.onUndo(func(ctx context.Context) error { return l.data.DropPending(ctx, m.ID) })
	data, err := l.data.Provision(ctx, m.ID, m.Needs)
	if err != nil {
		return App{}, err
	}
	env := append(data.Env, "OLLINONE_APP_URL="+l.appURL(host))
	for _, s := range in.settings {
		env = append(env, s.Key+"="+s.Value)
	}

	// The App signs Users in through the Hub. Its client goes with its
	// record if the install fails; removing it first keeps undo explicit.
	in.onUndo(func(ctx context.Context) error { return l.clients.Unregister(ctx, m.ID) })
	creds, err := l.clients.Register(ctx, m.ID, l.redirectURIs(host, m.OIDC.RedirectPaths))
	if err != nil {
		return App{}, err
	}
	env = append(env,
		"OLLINONE_OIDC_ISSUER="+creds.Issuer,
		"OLLINONE_OIDC_CLIENT_ID="+creds.ClientID,
		"OLLINONE_OIDC_CLIENT_SECRET="+creds.ClientSecret,
		"OLLINONE_HUB_CA="+l.rootCAPEM(),
	)
	if l.cfg.Notices != nil {
		env = append(env, notices.KeyEnv+"="+l.cfg.Notices.PublicKey())
	}

	in.onUndo(func(ctx context.Context) error { return l.docker.removeApp(ctx, m.ID) })
	if err := l.docker.createApp(ctx, m, env, data.Volumes, l.caddyAliases()); err != nil {
		return App{}, err
	}

	in.onUndo(func(ctx context.Context) error { return l.syncRoutes(ctx, "") })
	if err := l.syncRoutes(ctx, m.ID); err != nil {
		return App{}, err
	}

	if err := l.waitHealthy(ctx, m, host); err != nil {
		return App{}, err
	}

	if err := l.data.Keep(ctx, m.ID); err != nil {
		return App{}, err
	}
	if err := l.data.RaiseDataVersion(ctx, m.ID, m.DataVersion); err != nil {
		return App{}, err
	}
	// User Deletions that happened while the App was Uninstalled reach
	// it before anyone can use it. A User erased while those are sent is
	// caught by the check below, and sent too.
	for range 3 {
		if l.cfg.Notices != nil {
			if err = l.cfg.Notices.Deliver(ctx, m.ID); err != nil {
				return App{}, err
			}
		}
		err = pgx.BeginFunc(ctx, l.db, func(tx pgx.Tx) error { return markInstalled(ctx, tx, m.ID) })
		if !errors.Is(err, errNoticesPending) {
			break
		}
	}
	if err != nil {
		return App{}, err
	}
	return l.withRemoteURL(App{ID: m.ID, Name: m.Name, Version: m.Version, Source: in.source, URL: "https://" + host, SisterApp: m.SisterApp}, host), nil
}

// errNoticesPending means a notice was queued for an App while it was
// being installed, so it cannot be marked running yet.
var errNoticesPending = errors.New("lifecycle: User Deletion notices are still waiting for the App")

// markInstalled marks an App running once no notice waits for it. Holding
// notice_deliveries in share mode keeps a User from being erased in
// between: once this commits, the App counts as installed and gets any
// later notice like every other App.
func markInstalled(ctx context.Context, tx pgx.Tx, appID string) error {
	if _, err := tx.Exec(ctx, `LOCK TABLE notice_deliveries IN SHARE MODE`); err != nil {
		return err
	}
	var waiting bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notice_deliveries
		WHERE app_id = $1 AND confirmed_at IS NULL)`, appID).Scan(&waiting); err != nil {
		return err
	}
	if waiting {
		return errNoticesPending
	}
	if _, err := tx.Exec(ctx, `UPDATE apps SET state = 'installed' WHERE id = $1`, appID); err != nil {
		return err
	}
	// Kept App Data it picked up is no longer an Uninstalled App's.
	_, err := tx.Exec(ctx, `DELETE FROM uninstalled_apps WHERE id = $1`, appID)
	return err
}

// saveSettings records the App's settings, sealing those of type secret.
func (in *install) saveSettings(ctx context.Context) error {
	for _, s := range in.settings {
		var value *string
		var sealed []byte
		if s.Secret {
			sealed = in.l.secrets.SealSetting(in.m.ID, s.Key, s.Value)
		} else {
			value = &s.Value
		}
		if _, err := in.l.db.Exec(ctx, `INSERT INTO app_settings (app_id, key, value, sealed) VALUES ($1, $2, $3, $4)`,
			in.m.ID, s.Key, value, sealed); err != nil {
			return fmt.Errorf("lifecycle: saving setting %s: %w", s.Key, err)
		}
	}
	return nil
}

// syncRoutes pushes the routes of every installed App to Caddy, plus the
// route of the App being installed when installing is not empty.
func (l *Lifecycle) syncRoutes(ctx context.Context, installing string) error {
	rows, err := l.db.Query(ctx, `SELECT id, host, upstream FROM apps
		WHERE state = 'installed' OR id = $1 ORDER BY id`, installing)
	if err != nil {
		return err
	}
	routes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (router.AppRoute, error) {
		var a router.AppRoute
		err := r.Scan(&a.AppID, &a.Host, &a.Upstream)
		a.RemoteHost = l.remoteHost(a.Host)
		return a, err
	})
	if err != nil {
		return err
	}
	return l.router.Sync(ctx, l.remoteHub(), routes)
}

// waitHealthy waits until the App answers its health check through Caddy
// at its own address, failing early when one of its containers stops.
func (l *Lifecycle) waitHealthy(ctx context.Context, m *apppackage.Manifest, host string) error {
	ctx, cancel := context.WithTimeout(ctx, l.cfg.StartTimeout)
	defer cancel()
	var last string
	for {
		if err := l.docker.appRunning(ctx, m); err != nil {
			return err
		}
		if last = l.checkHealth(ctx, host, m.Web.HealthCheck); last == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("lifecycle: the App did not pass its health check %s within %s (last: %s)",
				m.Web.HealthCheck, l.cfg.StartTimeout, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Recover rolls back installs a stopped Hub left unfinished, removes
// Docker objects of this Hub that belong to no installed App, shuts the
// kept App Data of Apps that are not installed, and pushes
// the installed Apps' routes to Caddy. Run it once at start, before
// serving installs.
func (l *Lifecycle) Recover(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query(ctx, `SELECT id FROM apps WHERE state = 'installing'`)
	if err != nil {
		return err
	}
	unfinished, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	pending, err := l.data.PendingApps(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range append(unfinished, pending...) {
		l.log.Warn("rolling back an unfinished install", "app", id)
		errs = append(errs, l.data.DropPending(ctx, id))
	}
	if _, err := l.db.Exec(ctx, `DELETE FROM apps WHERE state = 'installing'`); err != nil {
		errs = append(errs, err)
	}
	installed, err := l.List(ctx)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, a := range installed {
		keep[a.ID] = true
	}
	if err := l.docker.removeOrphans(ctx, keep); err != nil {
		// Docker trouble must not keep the Hub itself from starting.
		l.log.Error("removing leftover App containers", "err", err)
	}
	// Finish Uninstalls a stopped Hub left halfway: kept App Data stays
	// shut while its App is not installed.
	uninstalled, err := l.uninstalledWithData(ctx)
	errs = append(errs, err)
	for _, id := range uninstalled {
		errs = append(errs, l.data.Release(ctx, id))
	}
	// Routes, and Apps' addresses in case the Hub stopped while turning
	// remote access on or off.
	errs = append(errs, l.readdress(ctx))
	return errors.Join(errs...)
}

// withRemoteURL sets a.RemoteURL for the App served at host.
func (l *Lifecycle) withRemoteURL(a App, host string) App {
	if r := l.remoteHost(host); r != "" {
		a.RemoteURL = "https://" + r
	}
	return a
}

// rootCAPEM is the Hub's root certificate in PEM, which Apps trust to
// reach the Hub over HTTPS.
func (l *Lifecycle) rootCAPEM() string {
	if l.cfg.RootCA == nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: l.cfg.RootCA.Raw}))
}

func webImage(m *apppackage.Manifest) apppackage.Image {
	for _, img := range m.Images {
		if img.Web {
			return img
		}
	}
	return apppackage.Image{}
}
