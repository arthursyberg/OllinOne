package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// outage is how long the Tunnel has been down, as the Hub saw it. Tunnel
// Repair opens once it has lasted threshold, and closes as soon as the
// Tunnel connects again. A Hub that starts with its Tunnel down counts
// the outage from its first look.
type outage struct {
	threshold time.Duration
	// downSince is when the Hub first saw the Tunnel down in this outage;
	// zero while it is connected or before the Hub has looked.
	downSince time.Time
}

// observe records whether the Tunnel is connected at now.
func (o *outage) observe(connected bool, now time.Time) {
	switch {
	case connected:
		o.downSince = time.Time{}
	case o.downSince.IsZero():
		o.downSince = now
	}
}

// repairOpen reports whether, at now, the Tunnel has been down for the
// threshold.
func (o *outage) repairOpen(now time.Time) bool {
	return !o.downSince.IsZero() && now.Sub(o.downSince) >= o.threshold
}

// Tunnel Repair, and changes of a set-up Tunnel.
//
// The Hub watches whether cloudflared is connected. Once the Tunnel has
// been down for Config.RepairAfter, nobody can reach the Hub: it raises
// a TunnelDown Alert, which an Admin sees once the Hub is back, and the
// Core's own address offers Tunnel Repair on the home network until the
// Tunnel connects again.
//
// A Change replaces the token, and maybe the domain, of a set-up Tunnel,
// with the same checks as setup, and saves nothing until both pass: the
// new tunnel must connect to Cloudflare (BeginChange), and a browser must
// follow a one-time link to https://hub.<domain> through it, which proves
// its routes work (FinishChange). A Change whose link is not followed in
// time is given up, and the saved token runs again.

// Change is a Change waiting for its link.
type Change struct {
	// Domain is the domain the Tunnel moves to (the saved one when only
	// the token changes); Link the one-time token the link carries.
	Domain string
	Link   string
	// Expires is when the Change is given up unless its link is followed.
	Expires time.Time
}

// Errors of Changes.
var (
	// ErrNotSetUp means the Tunnel has not been through setup yet: setup,
	// not a Change, gives it its token.
	ErrNotSetUp = errors.New("the Tunnel is not set up yet: finish first-run setup")
	// ErrBadChangeLink means a Change's link is unknown, used, expired,
	// or followed at another address than the Change's.
	ErrBadChangeLink = errors.New("this link was already used, is too old, or is not for this address: start again at the Core's own address")
	// ErrNotAllMoved means a Change to a new domain is saved and the Hub is
	// there, but some Apps are not at their new addresses yet.
	ErrNotAllMoved = errors.New("the new domain is saved, but not every App could be moved to it: the Hub tries again when it restarts")
)

// RepairOpen reports whether Tunnel Repair is offered: the Tunnel is set
// up and has been down for Config.RepairAfter. It asks cloudflared, so
// Tunnel Repair closes the moment the Tunnel is back. While a Change is
// checked or waits for its link, its new tunnel is the one connected, which
// says nothing of the saved one: the outage goes on until the Change is
// finished.
func (s *Service) RepairOpen(ctx context.Context) (bool, error) {
	v, ok, err := s.load(ctx)
	if err != nil || !ok || !v.verified {
		return false, err
	}
	// Look only while nobody changes the Tunnel: holding mu, a token being
	// checked is never mistaken for the saved one.
	if s.mu.TryLock() {
		v, _, err = s.load(ctx)
		if err == nil && !v.changing {
			s.observe(s.cfg.Connector.Ready(ctx))
		}
		s.mu.Unlock()
		if err != nil {
			return false, err
		}
	}
	s.outageMu.Lock()
	defer s.outageMu.Unlock()
	return s.outage.repairOpen(time.Now()), nil
}

func (s *Service) observe(connected bool) {
	s.outageMu.Lock()
	defer s.outageMu.Unlock()
	s.outage.observe(connected, time.Now())
}

// Watch checks the Tunnel every interval until ctx ends: it gives up a
// Change whose link was not followed in time, and raises a TunnelDown
// Alert while Tunnel Repair is open, clearing it once the Tunnel is back.
func (s *Service) Watch(ctx context.Context, interval time.Duration, al *alerts.Alerts) {
	alerts.Every(ctx, interval, func() {
		if err := s.watch(ctx, al); err != nil && ctx.Err() == nil {
			s.cfg.Log.Warn("checking the Tunnel", "err", err)
		}
	})
}

// tunnelSubject is the TunnelDown Alert's subject: there is one Tunnel.
const tunnelSubject = "tunnel"

func (s *Service) watch(ctx context.Context, al *alerts.Alerts) error {
	if err := s.giveUpStaleChange(ctx); err != nil {
		return err
	}
	open, err := s.RepairOpen(ctx)
	if err != nil {
		return err
	}
	if !open {
		return al.Clear(ctx, alerts.TunnelDown, tunnelSubject)
	}
	return al.Raise(ctx, alerts.TunnelDown, tunnelSubject, fmt.Sprintf(
		"The Tunnel has been disconnected from Cloudflare for over %s, so nobody can reach the Hub. "+
			"If its token was revoked or the tunnel deleted, open Tunnel Repair at the Core's own address "+
			"from your home network, with the recovery code from your Recovery Kit.", s.cfg.RepairAfter))
}

// BeginChange checks a new tunnel token, and a new domain if typedDomain
// is not empty: it runs cloudflared with the token and waits for it to
// connect. On failure it returns a *CheckError (or the token's or domain's
// error), the saved token runs again, and nothing changes. On success the
// new tunnel keeps running, nothing is saved yet, and the Change waits
// for its link, replacing any Change that waited before. The caller checks
// who may change the Tunnel.
func (s *Service) BeginChange(ctx context.Context, pastedToken, typedDomain string) (Change, error) {
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok, err := s.load(ctx)
	if err != nil {
		return Change{}, err
	}
	if !ok || !v.verified {
		return Change{}, ErrNotSetUp
	}
	tok, err := ParseToken(pastedToken)
	if err != nil {
		return Change{}, err
	}
	domain := v.domain
	if typedDomain != "" {
		if domain, err = ParseDomain(typedDomain); err != nil {
			return Change{}, err
		}
	}
	c, err := s.tryChange(ctx, tok, domain, v.domain)
	if err != nil {
		if rerr := s.revert(ctx, v.token); rerr != nil {
			s.cfg.Log.Error("going back to the saved tunnel", "err", rerr)
		}
		return Change{}, err
	}
	return c, nil
}

// tryChange runs cloudflared with tok until it connects, then leaves the
// Change waiting for its link. On an error the caller reverts. s.mu is held.
func (s *Service) tryChange(ctx context.Context, tok Token, domain, savedDomain string) (Change, error) {
	if err := s.check(ctx, tok.Value); err != nil {
		return Change{}, err
	}
	link := newSecret()
	var expires time.Time
	err := s.cfg.DB.QueryRow(ctx, `UPDATE tunnel SET change_token_sealed = $1, change_tunnel_id = $2,
			change_domain = $3, change_link_hash = $4,
			change_expires_at = now() + make_interval(secs => $5)
		RETURNING change_expires_at`,
		s.cfg.Box.Seal(sealLabel, tok.Value), tok.TunnelID, domain, hash(link), s.cfg.SetupTokenLifetime.Seconds()).
		Scan(&expires)
	if err != nil {
		return Change{}, fmt.Errorf("tunnel: %w", err)
	}
	if err := s.trial(ctx, domain, savedDomain); err != nil {
		return Change{}, err
	}
	return Change{Domain: domain, Link: link, Expires: expires}, nil
}

// trial serves hub.<domain> through the Tunnel for a Change, in place of
// an earlier Change's domain. The saved domain is served already.
func (s *Service) trial(ctx context.Context, domain, savedDomain string) error {
	if s.cfg.Trial == nil {
		return nil
	}
	if domain == savedDomain {
		domain = ""
	}
	return s.cfg.Trial(ctx, domain)
}

// revert runs the saved token again and then forgets the Change, in that
// order, so a Change whose tunnel still runs is never forgotten. s.mu is
// held.
func (s *Service) revert(ctx context.Context, savedToken string) error {
	if err := s.cfg.Connector.Start(ctx, savedToken); err != nil {
		return err
	}
	return s.dropChange(ctx)
}

// PendingChange returns the Change that waits for its link, without its
// link, and whether there is one.
func (s *Service) PendingChange(ctx context.Context) (Change, bool, error) {
	var c Change
	err := s.cfg.DB.QueryRow(ctx, `SELECT change_domain, change_expires_at FROM tunnel
		WHERE change_link_hash IS NOT NULL`).Scan(&c.Domain, &c.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return Change{}, false, nil
	}
	if err != nil {
		return Change{}, false, fmt.Errorf("tunnel: %w", err)
	}
	return c, true, nil
}

// FinishChange takes a Change's link that came in through the Tunnel (the
// caller checks it did) at host: when host is hub.<the Change's domain>,
// the new tunnel's routes work, so the Change is saved, and the rest of
// the Hub is told a new domain. Anything else is ErrBadChangeLink. With
// ErrNotAllMoved the Change is saved all the same, and Status holds.
func (s *Service) FinishChange(ctx context.Context, link, host string) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	if !ok || !v.changing {
		return Status{}, ErrBadChangeLink
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	var next saved
	var sealed []byte
	err = s.cfg.DB.QueryRow(ctx, `UPDATE tunnel SET domain = change_domain, tunnel_id = change_tunnel_id,
			token_sealed = change_token_sealed, change_token_sealed = NULL, change_tunnel_id = NULL,
			change_domain = NULL, change_link_hash = NULL, change_expires_at = NULL, updated_at = now()
		WHERE change_link_hash = $1 AND change_expires_at > now() AND lower($2) = $3 || change_domain
		RETURNING domain, tunnel_id, token_sealed, verified`, hash(link), host, HubHostLabel+".").
		Scan(&next.domain, &next.tunnelID, &sealed, &next.verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, ErrBadChangeLink
	}
	if err != nil {
		return Status{}, fmt.Errorf("tunnel: %w", err)
	}
	if next.token, err = s.cfg.Box.Open(sealLabel, sealed); err != nil {
		return Status{}, fmt.Errorf("tunnel: the new tunnel token: %w", err)
	}
	s.observe(true)
	if next.domain != v.domain {
		applyErr := s.cfg.Apply(ctx, next.domain)
		// Only now: until then the trial is what serves the new address.
		if err := s.trial(ctx, next.domain, next.domain); err != nil {
			s.cfg.Log.Error("ending the trial of the new domain", "err", err)
		}
		if applyErr != nil {
			s.cfg.Log.Error("moving the Hub to its new domain", "err", applyErr)
			return next.status(s.cfg.Connector.Ready(ctx)), ErrNotAllMoved
		}
	}
	return next.status(s.cfg.Connector.Ready(ctx)), nil
}

// giveUpStaleChange gives up a Change whose link was not followed in
// time: the saved token runs again.
func (s *Service) giveUpStaleChange(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var stale bool
	err := s.cfg.DB.QueryRow(ctx, `SELECT change_expires_at <= now() FROM tunnel
		WHERE change_link_hash IS NOT NULL`).Scan(&stale)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !stale) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tunnel: %w", err)
	}
	v, _, err := s.load(ctx)
	if err != nil {
		return err
	}
	s.cfg.Log.Info("giving up a change of the Tunnel whose link was not followed in time")
	return s.revert(ctx, v.token)
}

// dropChange forgets the Change that waits, if any, and stops serving the
// Hub at its domain. It leaves cloudflared alone.
func (s *Service) dropChange(ctx context.Context) error {
	tag, err := s.cfg.DB.Exec(ctx, `UPDATE tunnel SET change_token_sealed = NULL, change_tunnel_id = NULL,
		change_domain = NULL, change_link_hash = NULL, change_expires_at = NULL
		WHERE change_link_hash IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("tunnel: %w", err)
	}
	if tag.RowsAffected() > 0 && s.cfg.Trial != nil {
		return s.cfg.Trial(ctx, "")
	}
	return nil
}
