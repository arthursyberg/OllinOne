// Package remoteaccess is Remote Access: it lets an Admin reach the Hub
// and every App from anywhere through their own domain on Cloudflare
// Tunnel, and turn that off again at any time.
//
// The Admin creates a tunnel in their own Cloudflare account and pastes its
// token. The Hub runs cloudflared with it and saves nothing until the
// tunnel is connected to Cloudflare. Then it tells the rest of the Hub the
// remote domain (an Applier): the Hub is served at hub.<domain>, every App
// at <address>.<domain>, with the same sign-in and restrictions as at
// home. Cloudflare ends HTTPS at its edge, so it can see the traffic that
// passes through its tunnel; the Hub says so before the Admin turns it on.
package remoteaccess

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/secrets"
)

// Connector runs cloudflared.
type Connector interface {
	// Start runs cloudflared with token, replacing any cloudflared the
	// Hub ran before. It does not wait for the tunnel to connect.
	Start(ctx context.Context, token string) error
	// Running reports whether cloudflared is running, as the Hub would
	// start it now.
	Running(ctx context.Context) (bool, error)
	// Ready reports whether cloudflared has a connection to Cloudflare.
	Ready(ctx context.Context) bool
	// Logs returns the last lines cloudflared wrote.
	Logs(ctx context.Context, lines int) []string
	// Stop removes cloudflared. Stopping when it is not running is fine.
	Stop(ctx context.Context) error
}

// Applier tells the rest of the Hub the remote domain, or "" when remote
// access goes off: the Hub's address and issuer, Caddy's routes, and every
// App's addresses.
type Applier func(ctx context.Context, domain string) error

// Status is remote access as the Admin sees it.
type Status struct {
	// On says whether remote access is on.
	On bool
	// Domain and TunnelID are the ones last connected; empty if remote
	// access was never set up.
	Domain   string
	TunnelID string
	// Connected says whether cloudflared is connected to Cloudflare now.
	Connected bool
}

// CheckError means cloudflared did not connect to Cloudflare in time, so
// nothing was saved. Logs are its last lines, which say why.
type CheckError struct {
	Logs []string
}

func (e *CheckError) Error() string {
	return "the tunnel did not connect to Cloudflare; check the token, and that this machine reaches the internet"
}

// ErrNotSetUp means remote access was turned on without a token while
// none was ever saved.
var ErrNotSetUp = errors.New("remote access has not been set up: paste a tunnel token first")

// Config is what Service needs.
type Config struct {
	DB        *pgxpool.Pool
	Box       *secrets.Box
	Connector Connector
	Apply     Applier
	// CheckTimeout bounds how long a new tunnel may take to connect.
	CheckTimeout time.Duration
	Log          *slog.Logger
}

// Service is Remote Access.
type Service struct {
	cfg Config
	// mu serialises turning remote access on and off.
	mu sync.Mutex
}

// New returns the Remote Access service.
func New(cfg Config) *Service {
	if cfg.CheckTimeout <= 0 {
		cfg.CheckTimeout = 30 * time.Second
	}
	return &Service{cfg: cfg}
}

const sealLabel = "remote-access"

type saved struct {
	domain, tunnelID, token string
	enabled                 bool
}

func (s *Service) load(ctx context.Context) (saved, bool, error) {
	var v saved
	var sealed []byte
	err := s.cfg.DB.QueryRow(ctx, `SELECT domain, tunnel_id, token_sealed, enabled FROM remote_access`).
		Scan(&v.domain, &v.tunnelID, &sealed, &v.enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return saved{}, false, nil
	}
	if err != nil {
		return saved{}, false, fmt.Errorf("remoteaccess: %w", err)
	}
	if v.token, err = s.cfg.Box.Open(sealLabel, sealed); err != nil {
		return saved{}, false, fmt.Errorf("remoteaccess: the saved tunnel token: %w", err)
	}
	return v, true, nil
}

func (s *Service) save(ctx context.Context, v saved) error {
	_, err := s.cfg.DB.Exec(ctx, `INSERT INTO remote_access (domain, tunnel_id, token_sealed, enabled)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (singleton) DO UPDATE SET domain = EXCLUDED.domain, tunnel_id = EXCLUDED.tunnel_id,
			token_sealed = EXCLUDED.token_sealed, enabled = EXCLUDED.enabled, updated_at = now()`,
		v.domain, v.tunnelID, s.cfg.Box.Seal(sealLabel, v.token), v.enabled)
	if err != nil {
		return fmt.Errorf("remoteaccess: %w", err)
	}
	return nil
}

// Domain returns the Admin's domain if remote access is on, and "" if it
// is off. The Hub reads it at start, before it serves anything.
func (s *Service) Domain(ctx context.Context) (string, error) {
	v, ok, err := s.load(ctx)
	if err != nil || !ok || !v.enabled {
		return "", err
	}
	return v.domain, nil
}

// Resume makes sure cloudflared runs at Hub start if remote access is on
// (Docker normally keeps it running across restarts), and that it does not
// if remote access is off.
func (s *Service) Resume(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !ok || !v.enabled {
		return s.cfg.Connector.Stop(ctx)
	}
	running, err := s.cfg.Connector.Running(ctx)
	if err != nil || running {
		return err
	}
	return s.cfg.Connector.Start(ctx, v.token)
}

// Status returns remote access as it is now.
func (s *Service) Status(ctx context.Context) (Status, error) {
	v, ok, err := s.load(ctx)
	if err != nil || !ok {
		return Status{}, err
	}
	st := Status{On: v.enabled, Domain: v.domain, TunnelID: v.tunnelID}
	if v.enabled {
		st.Connected = s.cfg.Connector.Ready(ctx)
	}
	return st, nil
}

// TurnOn connects the Hub to Cloudflare through the tunnel whose token the
// Admin pasted, serving it under domain. It checks the tunnel connects
// before it saves anything or changes any address; on failure it returns
// a *CheckError and remote access stays as it was. An empty pastedToken
// (and domain) reuses the ones saved when remote access was last on.
func (s *Service) TurnOn(ctx context.Context, domain, pastedToken string) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, hadPrev, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	next := saved{enabled: true}
	if strings.TrimSpace(pastedToken) == "" {
		if !hadPrev {
			return Status{}, ErrNotSetUp
		}
		next.token, next.tunnelID = prev.token, prev.tunnelID
	} else {
		tok, err := ParseToken(pastedToken)
		if err != nil {
			return Status{}, err
		}
		next.token, next.tunnelID = tok.Value, tok.TunnelID
	}
	if strings.TrimSpace(domain) == "" && hadPrev {
		next.domain = prev.domain
	} else if next.domain, err = ParseDomain(domain); err != nil {
		return Status{}, err
	}

	if err := s.check(ctx, next.token); err != nil {
		// Leave things as they were: the old tunnel back if one ran.
		if hadPrev && prev.enabled {
			if rerr := s.cfg.Connector.Start(ctx, prev.token); rerr != nil {
				s.cfg.Log.Error("restarting the previous tunnel", "err", rerr)
			}
		}
		return Status{}, err
	}
	if err := s.save(ctx, next); err != nil {
		return Status{}, err
	}
	if err := s.cfg.Apply(ctx, next.domain); err != nil {
		return Status{}, fmt.Errorf("remoteaccess: the tunnel is up, but not every address could be changed (the Hub tries again when it restarts): %w", err)
	}
	return Status{On: true, Domain: next.domain, TunnelID: next.tunnelID, Connected: true}, nil
}

// check starts cloudflared with token and waits until it connects. If it
// does not in time, cloudflared is stopped and a *CheckError says why.
func (s *Service) check(ctx context.Context, token string) error {
	if err := s.cfg.Connector.Start(ctx, token); err != nil {
		return err
	}
	deadline := time.Now().Add(s.cfg.CheckTimeout)
	for time.Now().Before(deadline) {
		if s.cfg.Connector.Ready(ctx) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	logs := s.cfg.Connector.Logs(ctx, 20)
	if err := s.cfg.Connector.Stop(ctx); err != nil {
		s.cfg.Log.Error("stopping a tunnel that did not connect", "err", err)
	}
	return &CheckError{Logs: logs}
}

// TurnOff stops serving the Hub and Apps through the tunnel: their remote
// addresses go from every App, and cloudflared stops. The domain and token
// stay saved, so remote access can be turned on again without pasting.
func (s *Service) TurnOff(ctx context.Context) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	if ok && v.enabled {
		v.enabled = false
		if err := s.save(ctx, v); err != nil {
			return Status{}, err
		}
	}
	// Even if nothing was saved as on, make sure nothing is left on.
	errs := []error{s.cfg.Apply(ctx, ""), s.cfg.Connector.Stop(ctx)}
	if err := errors.Join(errs...); err != nil {
		return Status{}, fmt.Errorf("remoteaccess: turning off: %w", err)
	}
	return Status{Domain: v.domain, TunnelID: v.tunnelID}, nil
}
