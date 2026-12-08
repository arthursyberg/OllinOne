// Command hub runs the OllinOne Hub: the web app a Core serves.
//
// It is configured through environment variables (see config.go) and is
// normally started by deploy/compose.yaml together with its PostgreSQL and
// Caddy.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/api"
	"github.com/arthursyberg/OllinOne/internal/homenet"
	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/internal/store"
	"github.com/arthursyberg/OllinOne/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("hub stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL, 60*time.Second)
	if err != nil {
		return err
	}
	defer db.Close()

	ca, err := router.LoadOrCreateCA(ctx, db)
	if err != nil {
		return err
	}
	if err := ca.WriteFiles(cfg.PKIDir); err != nil {
		return err
	}

	home, err := homenet.Parse(cfg.HomeNetworks)
	if err != nil {
		return err
	}
	rootCA, err := ca.Certificate()
	if err != nil {
		return err
	}

	rt := router.New(router.Config{
		CaddyAdmin:  cfg.CaddyAdmin,
		HubHosts:    cfg.HubHosts,
		HubUpstream: cfg.HubUpstream,
		CaddyPKIDir: cfg.PKIDir,
	})
	var srcs []sources.Source
	if cfg.OfficialSource != "" {
		srcs = append(srcs, sources.Source{Name: sources.Official, URL: cfg.OfficialSource})
	}
	if cfg.CommunitySource != "" {
		srcs = append(srcs, sources.Source{Name: sources.Community, URL: cfg.CommunitySource})
	}
	shop := sources.New(srcs, cfg.SourcesCache, log)
	users := identity.New(db)
	oidc, err := oidcprovider.New(ctx, db, users, "https://"+cfg.HubName, log)
	if err != nil {
		return err
	}
	apps, err := lifecycle.New(lifecycle.Config{
		Instance:     cfg.Instance,
		AppDomain:    cfg.AppDomain,
		CaddyHTTPS:   cfg.CaddyHTTPS,
		RootCA:       rootCA,
		StartTimeout: cfg.AppStartTimeout,
		HubName:      cfg.HubName,
	}, db, shop, provisioner.New(db, "postgres", 5432), rt, oidc, log)
	if err != nil {
		return err
	}
	defer apps.Close()

	problems := alerts.New(db)
	handler := api.New(api.Deps{
		Web:                 web.Dist(),
		Identity:            users,
		OIDC:                oidc,
		Shop:                shop,
		Lifecycle:           apps,
		Alerts:              problems,
		Home:                home,
		Proxies:             homenet.ResolvingProxies(cfg.TrustedProxies, time.Minute),
		DiskRecoveryKeyFile: cfg.DiskRecoveryKeyFile,
		Log:                 log,
	})
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("hub listening", "addr", cfg.Listen, "hosts", cfg.HubHosts)

	// Recover rolls back installs a stopped Hub left unfinished and pushes
	// every installed App's route to Caddy with the Hub's own.
	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = apps.Recover(syncCtx)
	cancel()
	if err != nil {
		return err
	}
	log.Info("caddy configured")
	// Watch Apps' health and the data disk's free space, raising Alerts.
	go apps.Watch(ctx, cfg.CheckInterval, problems)
	dataDisk := &alerts.DiskWatcher{Path: cfg.DataDiskPath, AlertPercent: cfg.DiskAlertPercent, Alerts: problems, Log: log}
	go dataDisk.Run(ctx, cfg.CheckInterval)
	go func() {
		if err := shop.Refresh(ctx); err != nil {
			log.Warn("fetching Sources", "err", err)
		}
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
