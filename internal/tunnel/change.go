package tunnel

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A change replaces the Tunnel's token, moves the Hub to another domain,
// or both, once first-run setup is done. It runs the same checks as setup
// and saves nothing unless both pass:
//
//  1. connect: a new token runs cloudflared, which must connect to
//     Cloudflare in time (as setup's first step);
//  2. verify: a browser must reach the Hub at https://hub.<domain> of the
//     changed Tunnel, through the Tunnel, with the change's one-time link
//     (as setup's last step). Under a new domain the Hub is served there
//     too (see Config.Verify) until the change ends.
//
// Only then is the change saved and, for a new domain, the rest of the
// Hub told (Config.Apply). A change whose token does not connect, whose
// link is not followed before it runs out, or that is called off, puts
// the Hub back exactly as it was: the old cloudflared, and nothing served
// at the new domain. A change lives in memory only: a Hub restarted while
// one is under way resumes the saved Tunnel, as if it never began.
//
// Connecting runs in the background, a moment after the change is asked
// for: replacing cloudflared cuts every connection through the old
// tunnel, the Admin's own request included, so the answer must leave
// first. The Admin's browser then follows the link.

// ChangeState is where a change stands.
type ChangeState string

const (
	// ChangeConnecting: the new token is being checked.
	ChangeConnecting ChangeState = "connecting"
	// ChangeVerifying: the Tunnel is connected as changed, and waits for
	// a browser to follow the link.
	ChangeVerifying ChangeState = "verifying"
	// ChangeDone: verified and saved.
	ChangeDone ChangeState = "done"
	// ChangeFailed: the new token did not connect, or the change could not
	// be prepared; the Hub is as it was.
	ChangeFailed ChangeState = "failed"
	// ChangeExpired: no browser followed the link in time; the Hub is as
	// it was.
	ChangeExpired ChangeState = "expired"
	// ChangeCancelled: called off; the Hub is as it was.
	ChangeCancelled ChangeState = "cancelled"
)

// Change is a change of the Tunnel as the Admin sees it.
type Change struct {
	State ChangeState
	// Domain and TunnelID are the Tunnel's once the change is saved.
	Domain   string
	TunnelID string
	// Logs are cloudflared's last lines when the new token did not
	// connect; Error says why a change failed otherwise.
	Logs  []string
	Error string
}

// Errors of changes.
var (
	// ErrNotSetUp means a change was asked for before first-run setup
	// verified the Tunnel.
	ErrNotSetUp = errors.New("the Tunnel is not set up yet: finish first-run setup first")
	// ErrNoChange means the token and domain asked for are the Tunnel's
	// already.
	ErrNoChange = errors.New("that is the Tunnel's token and domain already: paste a new token, type a new domain, or both")
	// ErrChangeUnderWay means another change has not ended yet.
	ErrChangeUnderWay = errors.New("another change of the Tunnel is under way: finish it or call it off first")
	// ErrNoChangeYet means no change was asked for since the Hub started.
	ErrNoChangeYet = errors.New("the Tunnel has not been changed since the Hub started")
	// ErrBadChangeToken means a change's link is unknown, used, or no
	// longer under way.
	ErrBadChangeToken = errors.New("this link is not for a change under way: it was used, ran out, or the change was called off")
	// ErrChangeConnecting means a change's link was followed before the
	// new token connected.
	ErrChangeConnecting = errors.New("the new tunnel is still connecting: try again in a moment")
	// ErrWrongAddress means a change's link was followed at another
	// address than the changed Tunnel's.
	ErrWrongAddress = errors.New("this link only works at the Hub's address under the changed Tunnel")
)

// answerGrace is how long a change waits before it replaces cloudflared,
// so the answer to the Admin leaves through the tunnel it came in by.
const answerGrace = 2 * time.Second

// change is the change under way, or the last one.
type change struct {
	Change
	next, prev saved
	linkHash   []byte
	expiry     *time.Timer
}

func (c *change) newToken() bool  { return c.next.token != c.prev.token }
func (c *change) newDomain() bool { return c.next.domain != c.prev.domain }
func (c *change) underWay() bool {
	return c.State == ChangeConnecting || c.State == ChangeVerifying
}

// StartChange begins a change to the token the Admin pasted and the domain
// they typed; an empty one keeps the Tunnel's. It checks both at once,
// and returns the change with the one-time token of its link, which leads
// to https://<HubHost(change.Domain)>. The rest runs in the background:
// see Change and FinishChange.
func (s *Service) StartChange(ctx context.Context, pastedToken, typedDomain string) (Change, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok, err := s.load(ctx)
	if err != nil {
		return Change{}, "", err
	}
	if !ok || !cur.verified || cur.domain == "" {
		return Change{}, "", ErrNotSetUp
	}
	if s.change != nil && s.change.underWay() {
		return Change{}, "", ErrChangeUnderWay
	}
	next := cur
	if strings.TrimSpace(pastedToken) != "" {
		tok, err := ParseToken(pastedToken)
		if err != nil {
			return Change{}, "", err
		}
		next.token, next.tunnelID = tok.Value, tok.TunnelID
	}
	if strings.TrimSpace(typedDomain) != "" {
		if next.domain, err = ParseDomain(typedDomain); err != nil {
			return Change{}, "", err
		}
	}
	if next.token == cur.token && next.domain == cur.domain {
		return Change{}, "", ErrNoChange
	}
	link := newSecret()
	c := &change{
		Change: Change{State: ChangeConnecting, Domain: next.domain, TunnelID: next.tunnelID},
		next:   next, prev: cur, linkHash: hash(link),
	}
	s.cmu.Lock()
	s.change = c
	s.cmu.Unlock()
	go s.connectChange(c)
	return c.Change, link, nil
}

// connectChange takes change c from connecting to verifying, or puts the
// Hub back as it was.
func (s *Service) connectChange(c *change) {
	ctx := context.Background()
	if c.newToken() {
		time.Sleep(answerGrace)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.change != c || c.State != ChangeConnecting {
		return // called off meanwhile
	}
	if c.newToken() {
		if err := s.check(ctx, c.next.token); err != nil {
			s.undo(ctx, c)
			var check *CheckError
			if !errors.As(err, &check) {
				s.cfg.Log.Error("connecting a changed Tunnel", "err", err)
				s.setState(c, ChangeFailed, func() { c.Error = "the new tunnel could not be started; try again" })
				return
			}
			s.setState(c, ChangeFailed, func() { c.Logs, c.Error = check.Logs, check.Error() })
			return
		}
	}
	if c.newDomain() {
		if err := s.cfg.Verify(ctx, c.next.domain); err != nil {
			s.cfg.Log.Error("serving the Hub at a changed Tunnel's domain", "err", err)
			s.undo(ctx, c)
			s.setState(c, ChangeFailed, func() { c.Error = "the Hub could not be served at the new domain; try again" })
			return
		}
	}
	c.expiry = time.AfterFunc(s.cfg.SetupTokenLifetime, func() { s.endChange(c, ChangeExpired) })
	s.setState(c, ChangeVerifying, nil)
}

// undo puts the Hub back as it was before change c: the old cloudflared,
// and nothing served at the new domain. The caller holds s.mu.
func (s *Service) undo(ctx context.Context, c *change) {
	if c.newToken() {
		err := s.cfg.Connector.Start(ctx, c.prev.token)
		if err == nil {
			err = s.waitReady(ctx)
		}
		if err != nil {
			s.cfg.Log.Error("restarting the Tunnel as it was", "err", err)
		}
	}
	if c.newDomain() {
		if err := s.cfg.Verify(ctx, ""); err != nil {
			s.cfg.Log.Error("no longer serving the Hub at a changed Tunnel's domain", "err", err)
		}
	}
}

// endChange ends change c as state, if it is still under way, and puts
// the Hub back as it was.
func (s *Service) endChange(c *change, state ChangeState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.change != c || !c.underWay() {
		return false
	}
	if c.expiry != nil {
		c.expiry.Stop()
	}
	if c.State == ChangeVerifying {
		// While connecting nothing has been touched yet: connectChange
		// sees the change is over and leaves it.
		s.undo(context.Background(), c)
	}
	s.setState(c, state, nil)
	return true
}

// setState moves change c to state, doing also, if given, under the lock
// readers of changes take. The caller holds s.mu.
func (s *Service) setState(c *change, state ChangeState, also func()) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	c.State = state
	if also != nil {
		also()
	}
}

// CurrentChange returns the change under way, or the last one since the
// Hub started; ErrNoChangeYet if there was none.
func (s *Service) CurrentChange() (Change, error) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.change == nil {
		return Change{}, ErrNoChangeYet
	}
	return s.change.Change, nil
}

// CancelChange calls off the change under way, putting the Hub back as it
// was. ErrNoChangeYet if none is under way.
func (s *Service) CancelChange() (Change, error) {
	s.mu.Lock()
	c := s.change
	s.mu.Unlock()
	if c == nil || !s.endChange(c, ChangeCancelled) {
		return Change{}, ErrNoChangeYet
	}
	return s.CurrentChange()
}

// FinishChange takes the one-time token of a change's link, which a
// browser brought to host through the Tunnel (the caller checks it came
// through the Tunnel). host must be the Hub's address under the changed
// Tunnel, which proves its routes work: the change is then saved and, for
// a new domain, the rest of the Hub told (Config.Apply), and the link is
// used up.
func (s *Service) FinishChange(ctx context.Context, link, host string) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.change
	if c == nil || !c.underWay() || subtle.ConstantTimeCompare(c.linkHash, hash(link)) != 1 {
		return Status{}, ErrBadChangeToken
	}
	if c.State == ChangeConnecting {
		return Status{}, ErrChangeConnecting
	}
	if !strings.EqualFold(host, HubHost(c.next.domain)) {
		return Status{}, ErrWrongAddress
	}
	if err := s.save(ctx, c.next); err != nil {
		return Status{}, err
	}
	c.expiry.Stop()
	s.setState(c, ChangeDone, nil)
	if c.newDomain() {
		if err := s.cfg.Apply(ctx, c.next.domain); err != nil {
			return Status{}, fmt.Errorf("tunnel: the change is saved, but not every address could be changed (the Hub tries again when it restarts): %w", err)
		}
	}
	return c.next.status(s.cfg.Connector.Ready(ctx)), nil
}
