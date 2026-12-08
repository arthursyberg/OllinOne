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
// and the PostgreSQL server join. Containers run without privileges, with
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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/router"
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
}

// Clients registers Apps with the Hub's OpenID Connect Provider. A client
// belongs to the App's record and goes when it does.
type Clients interface {
	Register(ctx context.Context, appID string, redirectURIs []string) (oidcprovider.Credentials, error)
	Unregister(ctx context.Context, appID string) error
}

// App is an installed App.
type App struct {
	ID      string
	Name    string
	Version string
	Source  sources.Name
	// URL is the App's own address.
	URL string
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

// Lifecycle installs and lists Apps.
type Lifecycle struct {
	cfg     Config
	db      *pgxpool.Pool
	shop    *sources.Shop
	data    *provisioner.Provisioner
	router  *router.Router
	clients Clients
	docker  *engine
	log     *slog.Logger
	probe   *http.Client

	// mu serialises installs and recovery, so the routes pushed to Caddy
	// always match the apps table.
	mu sync.Mutex
}

// New returns a Lifecycle. It talks to the Docker engine named by the
// usual DOCKER_* environment variables.
func New(cfg Config, db *pgxpool.Pool, shop *sources.Shop, data *provisioner.Provisioner, rt *router.Router, clients Clients, log *slog.Logger) (*Lifecycle, error) {
	docker, err := newEngine(cfg.Instance, cfg.HubName)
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
	return &Lifecycle{cfg: cfg, db: db, shop: shop, data: data, router: rt, clients: clients, docker: docker, log: log, probe: probe}, nil
}

// Close releases the Docker client.
func (l *Lifecycle) Close() error { return l.docker.Close() }

// List returns the installed Apps.
func (l *Lifecycle) List(ctx context.Context) ([]App, error) {
	rows, err := l.db.Query(ctx, `SELECT id, name, version, source, host FROM apps
		WHERE state = 'installed' ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (App, error) {
		var a App
		var host string
		err := r.Scan(&a.ID, &a.Name, &a.Version, &a.Source, &host)
		a.URL = "https://" + host
		return a, err
	})
}

// Install installs the App with the given id from the Shop and returns it
// once it answers its health check through its route. On failure nothing
// it created is left behind. Install carries on (and rolls back) even if
// ctx is cancelled after it starts, so a closed browser tab never leaves
// half an App.
func (l *Lifecycle) Install(ctx context.Context, appID string) (App, error) {
	listing, problems, err := l.shop.Check(ctx, appID)
	if err != nil {
		return App{}, err
	}
	m := listing.Manifest
	if len(problems) > 0 {
		return App{}, &RefusedError{Problems: problems}
	}
	if err := provisioner.Check(m.Needs); err != nil {
		return App{}, err
	}
	if l.cfg.AppDomain == "" {
		return App{}, ErrNoAppDomain
	}

	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	in := &install{l: l, m: m, source: listing.Source}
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
	undos  []func(context.Context) error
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

	_, err := l.db.Exec(ctx, `INSERT INTO apps (id, source, version, name, host, upstream, state)
		VALUES ($1, $2, $3, $4, $5, $6, 'installing')`, m.ID, in.source, m.Version, m.Name, host, upstream)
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
		_, err := l.db.Exec(ctx, `DELETE FROM apps WHERE id = $1 AND state = 'installing'`, m.ID)
		return err
	})

	for _, img := range m.Images {
		if err := l.docker.ensureImage(ctx, img.Image); err != nil {
			return App{}, err
		}
	}

	in.onUndo(func(ctx context.Context) error { return l.data.DropPending(ctx, m.ID) })
	env, err := l.data.Provision(ctx, m.ID, m.Needs)
	if err != nil {
		return App{}, err
	}
	env = append(env, "OLLINONE_APP_URL=https://"+host)

	// The App signs Users in through the Hub. Its client goes with its
	// record if the install fails; removing it first keeps undo explicit.
	in.onUndo(func(ctx context.Context) error { return l.clients.Unregister(ctx, m.ID) })
	redirects := make([]string, 0, len(m.OIDC.RedirectPaths))
	for _, p := range m.OIDC.RedirectPaths {
		redirects = append(redirects, "https://"+host+p)
	}
	creds, err := l.clients.Register(ctx, m.ID, redirects)
	if err != nil {
		return App{}, err
	}
	env = append(env,
		"OLLINONE_OIDC_ISSUER="+creds.Issuer,
		"OLLINONE_OIDC_CLIENT_ID="+creds.ClientID,
		"OLLINONE_OIDC_CLIENT_SECRET="+creds.ClientSecret,
		"OLLINONE_HUB_CA="+l.rootCAPEM(),
	)

	in.onUndo(func(ctx context.Context) error { return l.docker.removeApp(ctx, m.ID) })
	if err := l.docker.createApp(ctx, m, env); err != nil {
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
	if _, err := l.db.Exec(ctx, `UPDATE apps SET state = 'installed' WHERE id = $1`, m.ID); err != nil {
		return App{}, err
	}
	return App{ID: m.ID, Name: m.Name, Version: m.Version, Source: in.source, URL: "https://" + host}, nil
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
		return a, r.Scan(&a.AppID, &a.Host, &a.Upstream)
	})
	if err != nil {
		return err
	}
	return l.router.Sync(ctx, routes)
}

// waitHealthy waits until the App answers its health check through Caddy
// at its own address, failing early when one of its containers stops.
func (l *Lifecycle) waitHealthy(ctx context.Context, m *apppackage.Manifest, host string) error {
	ctx, cancel := context.WithTimeout(ctx, l.cfg.StartTimeout)
	defer cancel()
	url := "https://" + host + m.Web.HealthCheck
	var last string
	for {
		if err := l.docker.appRunning(ctx, m); err != nil {
			return err
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := l.probe.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			last = resp.Status
		} else {
			last = err.Error()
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
// Docker objects of this Hub that belong to no installed App, and pushes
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
	errs = append(errs, l.syncRoutes(ctx, ""))
	return errors.Join(errs...)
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
