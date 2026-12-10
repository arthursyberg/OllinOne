package tunnel

import (
	"context"
	"fmt"
	"time"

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

// Tunnel Repair.
//
// The Hub watches whether cloudflared is connected. Once the Tunnel has
// been down for Config.RepairAfter, nobody can reach the Hub: it raises
// a TunnelDown Alert, which an Admin sees once the Hub is back, and the
// Core's own address offers Tunnel Repair on the home network until the
// Tunnel connects again. A repair is a change of the Tunnel as settings
// make (see change.go), begun with a new token from there.

// RepairOpen reports whether Tunnel Repair is offered: the Tunnel is set
// up and has been down for Config.RepairAfter. It asks cloudflared, so
// Tunnel Repair closes the moment the Tunnel is back. While a change is
// checked or waits for its link, its new tunnel is the one connected, which
// says nothing of the saved one: the outage goes on until the change is
// over.
func (s *Service) RepairOpen(ctx context.Context) (bool, error) {
	v, ok, err := s.load(ctx)
	if err != nil || !ok || !v.verified {
		return false, err
	}
	// Look only while nobody changes the Tunnel: holding mu, a token being
	// checked is never mistaken for the saved one.
	if s.mu.TryLock() {
		c, err := s.CurrentChange()
		if err != nil || !c.underWay() {
			s.observe(s.cfg.Connector.Ready(ctx))
		}
		s.mu.Unlock()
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

// Watch checks the Tunnel every interval until ctx ends: it raises a
// TunnelDown Alert while Tunnel Repair is open, clearing it once the
// Tunnel is back.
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

// Repair is Tunnel Repair's change to a new token, and a new domain if
// typedDomain is not empty. Unlike StartChange it waits until the new
// tunnel has connected, and the change is verifying, or has not: then it
// returns a *CheckError (or the token's or domain's error), and the Hub is
// as it was. It takes the place of a change that has not been verified, so
// an Admin whose link or routes were wrong can start over. The caller
// checks the recovery code, and that Tunnel Repair is open.
func (s *Service) Repair(ctx context.Context, pastedToken, typedDomain string) (Change, string, error) {
	// What is mistyped takes nothing's place.
	if _, err := changed(saved{}, pastedToken, typedDomain, true); err != nil {
		return Change{}, "", err
	}
	s.cmu.Lock()
	waiting := s.change
	s.cmu.Unlock()
	if waiting != nil {
		s.endChange(waiting, ChangeCancelled, ErrChangeCalledOff, 0)
		if s.snapshot(waiting).State == ChangeUndoing {
			<-waiting.ended
		}
	}
	c, link, err := s.startChange(context.WithoutCancel(ctx), pastedToken, typedDomain, true)
	if err != nil {
		return Change{}, "", err
	}
	select {
	case <-c.connected:
		return s.snapshot(c), link, nil
	case <-c.ended:
		s.cmu.Lock()
		defer s.cmu.Unlock()
		return Change{}, "", c.cause
	}
}
