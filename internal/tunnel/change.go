package tunnel

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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
//     too (see Config.AlsoServe) until the change ends.
//
// Only then is the change saved and, for a new domain, every session and
// token ended with it (Config.EndSessions) and the rest of the Hub told
// (Config.Apply). A change whose token does not connect, whose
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
	// ChangeMoving: verified and saved; the Apps are getting their
	// addresses under the new domain.
	ChangeMoving ChangeState = "moving"
	// ChangeUndoing: over without being saved; the Hub is being put back
	// as it was.
	ChangeUndoing ChangeState = "undoing"
	// ChangeDone: verified and saved, and the Apps have moved.
	ChangeDone ChangeState = "done"
	// ChangeFailed: the new token did not connect, or the change could not
	// be prepared or saved.
	ChangeFailed ChangeState = "failed"
	// ChangeExpired: no browser followed the link in time.
	ChangeExpired ChangeState = "expired"
	// ChangeCancelled: called off.
	ChangeCancelled ChangeState = "cancelled"
)

// Change is a change of the Tunnel as the Admin sees it.
type Change struct {
	State ChangeState
	// Domain and TunnelID are the Tunnel's once the change is saved.
	Domain   string
	TunnelID string
	// Logs are cloudflared's last lines when the new token did not
	// connect. Error says why a change failed, and what could not be put
	// back or, once it is saved, moved.
	Logs  []string
	Error string
}

// underWay says whether the change has not ended yet.
func (c Change) underWay() bool {
	return slices.Contains([]ChangeState{ChangeConnecting, ChangeVerifying, ChangeMoving, ChangeUndoing}, c.State)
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
	// ErrNotUnderWay means there is no change to call off.
	ErrNotUnderWay = errors.New("no change of the Tunnel can be called off now")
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

const (
	// answerGrace is how long a change waits before it replaces
	// cloudflared, so the answer to the Admin leaves through the tunnel
	// it came in by.
	answerGrace = 2 * time.Second
	// moveWait is how long the browser that verified a new domain waits
	// for every App to move before it is told the change is saved anyway:
	// Cloudflare gives up on an answer after 100 seconds.
	moveWait = time.Minute
)

// change is the change under way, or the last one.
type change struct {
	// Change is read and written under Service.cmu.
	Change
	next, prev saved
	linkHash   []byte
	// ctx ends when the change does, so a check stops when it is called
	// off.
	ctx  context.Context
	stop context.CancelFunc
	// touched says connecting began, so there is something to undo. Read
	// and written under Service.mu.
	touched bool
}

func (c *change) newToken() bool  { return c.next.token != c.prev.token }
func (c *change) newDomain() bool { return c.next.domain != c.prev.domain }

// advance moves change c from one of the states from to state to, and
// reports whether it was in one. Whoever moves a change on owns what
// comes next, so a change never ends twice.
func (s *Service) advance(c *change, to ChangeState, from ...ChangeState) bool {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if !slices.Contains(from, c.State) {
		return false
	}
	c.State = to
	return true
}

// StartChange begins a change to the token the Admin pasted and the domain
// they typed; an empty one keeps the Tunnel's. It checks both at once,
// and returns the change with the one-time token of its link, which leads
// to https://<HubHost(change.Domain)>. The rest runs in the background:
// see CurrentChange and FinishChange.
func (s *Service) StartChange(ctx context.Context, pastedToken, typedDomain string) (Change, string, error) {
	// Before waiting for mu, which a change holds while it connects.
	if c, err := s.CurrentChange(); err == nil && c.underWay() {
		return Change{}, "", ErrChangeUnderWay
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok, err := s.load(ctx)
	if err != nil {
		return Change{}, "", err
	}
	if !ok || !cur.verified || cur.domain == "" {
		return Change{}, "", ErrNotSetUp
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
	c.ctx, c.stop = context.WithCancel(context.Background())
	started := c.Change
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.change != nil && s.change.underWay() {
		c.stop()
		return Change{}, "", ErrChangeUnderWay
	}
	s.change = c
	go s.connectChange(c)
	return started, link, nil
}

// connectChange takes change c from connecting to verifying, or ends it.
func (s *Service) connectChange(c *change) {
	if c.newToken() {
		time.Sleep(answerGrace)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.ctx.Err() != nil {
		return // called off meanwhile
	}
	c.touched = true
	if c.newToken() {
		if err := s.check(c.ctx, c.next.token); err != nil {
			var check *CheckError
			if errors.As(err, &check) {
				s.endChange(c, ChangeFailed, check.Error(), check.Logs, 0)
				return
			}
			if c.ctx.Err() == nil {
				s.cfg.Log.Error("connecting a changed Tunnel", "err", err)
			}
			s.endChange(c, ChangeFailed, "the new tunnel could not be started; try again", nil, 0)
			return
		}
	}
	if c.newDomain() {
		if err := s.cfg.AlsoServe(c.ctx, c.next.domain); err != nil {
			s.cfg.Log.Error("serving the Hub at a changed Tunnel's domain", "err", err)
			s.endChange(c, ChangeFailed, "the Hub could not be served at the new domain; try again", nil, 0)
			return
		}
	}
	if s.advance(c, ChangeVerifying, ChangeConnecting) {
		time.AfterFunc(s.cfg.SetupTokenLifetime, func() {
			s.endChange(c, ChangeExpired, "no browser reached the Hub through the changed Tunnel in time; check its routes in the Cloudflare dashboard", nil, 0)
		})
	}
}

// endChange ends change c without saving it, unless it is past that, and
// reports whether it did. In the background, after grace, it puts the Hub
// back as it was; only then is the change's state outcome.
func (s *Service) endChange(c *change, outcome ChangeState, reason string, logs []string, grace time.Duration) bool {
	if !s.advance(c, ChangeUndoing, ChangeConnecting, ChangeVerifying) {
		return false
	}
	c.stop()
	go func() {
		time.Sleep(grace)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.undo(context.Background(), c); err != nil {
			s.cfg.Log.Error("putting the Tunnel back as it was", "err", err)
			reason = strings.TrimPrefix(reason+". The Tunnel could not be put back as it was; restarting the Core tries again", ". ")
		}
		s.cmu.Lock()
		defer s.cmu.Unlock()
		c.State, c.Error, c.Logs = outcome, reason, logs
	}()
	return true
}

// undo puts the Hub back as it was before change c: the old cloudflared,
// and nothing served at the new domain. The caller holds s.mu.
func (s *Service) undo(ctx context.Context, c *change) error {
	if !c.touched {
		return nil
	}
	var errs []error
	if c.newToken() {
		// Without a cloudflared nobody reaches the Hub, so a passing
		// Docker failure must not decide it.
		err := s.cfg.Connector.Start(ctx, c.prev.token)
		for range 4 {
			if err == nil {
				break
			}
			time.Sleep(5 * time.Second)
			err = s.cfg.Connector.Start(ctx, c.prev.token)
		}
		if err == nil {
			err = s.waitReady(ctx)
		}
		errs = append(errs, err)
	}
	if c.newDomain() {
		errs = append(errs, s.cfg.AlsoServe(ctx, ""))
	}
	return errors.Join(errs...)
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

// CancelChange calls off the change under way. The Hub is put back as it
// was in the background, once the answer to the Admin has left through the
// tunnel it came in by. ErrNotUnderWay if there is none, or it is saved
// already.
func (s *Service) CancelChange() (Change, error) {
	s.cmu.Lock()
	c := s.change
	s.cmu.Unlock()
	if c == nil || !s.endChange(c, ChangeCancelled, "", nil, answerGrace) {
		return Change{}, ErrNotUnderWay
	}
	return s.CurrentChange()
}

// FinishChange takes the one-time token of a change's link, which a
// browser brought to host through the Tunnel (the caller checks it came
// through the Tunnel). host must be the Hub's address under the changed
// Tunnel, which proves its routes work: the change is then saved and the
// link used up. For a new domain every session and token ends with the
// save, and the rest of the Hub is told (Config.Apply); Apps that take
// long to move go on doing so after the answer.
func (s *Service) FinishChange(ctx context.Context, link, host string) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	c, err := s.arriveForChange(link, host)
	if err != nil {
		return Status{}, err
	}
	if err := s.saveChange(ctx, c); err != nil {
		// Nothing was saved: end the change as any other that failed.
		s.advance(c, ChangeVerifying, ChangeMoving)
		s.endChange(c, ChangeFailed, "the change could not be saved; try again", nil, answerGrace)
		return Status{}, err
	}
	c.stop()
	if !c.newDomain() {
		s.advance(c, ChangeDone, ChangeMoving)
		return c.next.status(s.cfg.Connector.Ready(ctx)), nil
	}
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		err := s.cfg.Apply(ctx, c.next.domain)
		s.cmu.Lock()
		defer s.cmu.Unlock()
		c.State = ChangeDone
		if err != nil {
			s.cfg.Log.Error("moving the Hub to a new domain", "err", err)
			c.Error = "the change is saved, but not every App could be moved; the Hub tries again when it restarts"
		}
	}()
	select {
	case <-moved:
	case <-time.After(moveWait):
	}
	return c.next.status(s.cfg.Connector.Ready(ctx)), nil
}

// arriveForChange uses up the change's link: it takes the change from
// verifying to moving if link and host are right.
func (s *Service) arriveForChange(link, host string) (*change, error) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	c := s.change
	if c == nil || subtle.ConstantTimeCompare(c.linkHash, hash(link)) != 1 {
		return nil, ErrBadChangeToken
	}
	switch {
	case c.State == ChangeConnecting:
		return nil, ErrChangeConnecting
	case c.State != ChangeVerifying:
		return nil, ErrBadChangeToken
	case !strings.EqualFold(host, HubHost(c.next.domain)):
		return nil, ErrWrongAddress
	}
	c.State = ChangeMoving
	return c, nil
}

// saveChange saves change c and, with it or not at all, ends every session
// and token if the domain is new: a Hub stopped right after has them
// ended too.
func (s *Service) saveChange(ctx context.Context, c *change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return pgx.BeginFunc(ctx, s.cfg.DB, func(tx pgx.Tx) error {
		if err := s.saveIn(ctx, tx, c.next); err != nil {
			return err
		}
		if !c.newDomain() {
			return nil
		}
		if err := s.cfg.EndSessions(ctx, tx); err != nil {
			return fmt.Errorf("tunnel: ending the old domain's sessions: %w", err)
		}
		return nil
	})
}
