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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/api"
	"github.com/arthursyberg/OllinOne/internal/homenet"
	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/store"
	"github.com/arthursyberg/OllinOne/internal/updates"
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
	var caddyConfigured atomic.Bool
	updateStatus := updates.Reader{Path: cfg.UpdateStatusFile}
	handler := api.New(api.Deps{
		Web:                 web.Dist(),
		Identity:            identity.New(db),
		Home:                home,
		Proxies:             homenet.ResolvingProxies(cfg.TrustedProxies, time.Minute),
		DiskRecoveryKeyFile: cfg.DiskRecoveryKeyFile,
		Updates:             updateStatus,
		Alerts:              alerts.New(db, updateStatus),
		Ready: func(ctx context.Context) error {
			if !caddyConfigured.Load() {
				return errors.New("caddy is not configured yet")
			}
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return db.Ping(ctx)
		},
		Log: log,
	})
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("hub listening", "addr", cfg.Listen, "hosts", cfg.HubHosts)

	rt := router.New(router.Config{
		CaddyAdmin:  cfg.CaddyAdmin,
		HubHosts:    cfg.HubHosts,
		HubUpstream: cfg.HubUpstream,
		CaddyPKIDir: cfg.PKIDir,
	})
	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = rt.Sync(syncCtx)
	cancel()
	if err != nil {
		return err
	}
	caddyConfigured.Store(true)
	log.Info("caddy configured")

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
