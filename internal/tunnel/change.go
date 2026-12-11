package tunnel

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A change replaces the Tunnel's token, moves the Hub to another domain,
// or both, once first-run setup is done. An Admin asks for one in settings
// (StartChange) or, while nobody can reach the Hub, in Tunnel Repair
// (Repair, in repair.go); there is only ever one at a time, since there is
// only one cloudflared. It runs the same checks as setup and saves nothing
// unless both pass:
//
//  1. connect: a new token runs cloudflared, which must connect to
//     Cloudflare in time (as setup's first step);
//  2. verify: a browser must reach the Hub at https://hub.<domain> of the
//     changed Tunnel, through the Tunnel, with the change's one-time link
//     (as setup's last step). Under a new domain the Hub is served there
//     too (see Config.Trial) until the change ends.
//
// Only then is the change saved and, for a new domain, every session and
// token ended with it (Config.EndSessions) and the rest of the Hub told
// (Config.Apply). A change whose token does not connect, whose
// link is not followed before it runs out, or that is called off, puts
// the Hub back exactly as it was: the old cloudflared, and nothing served
// at the new domain. A change lives in memory only: a Hub restarted while
// one is under way resumes the saved Tunnel, as if it never began.
//
// A change asked for in settings connects in the background, a moment
// after: replacing cloudflared cuts every connection through the old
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
	// Expires is when a change that is verifying is given up.
	Expires time.Time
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
	// ErrOtherTunnel means settings were asked to put another tunnel behind
	// the domain the Hub has. Cloudflare's DNS leads a name to one tunnel at
	// a time, so the names would have to be moved by hand while nobody can
	// reach the Hub.
	ErrOtherTunnel = errors.New("that token is for another tunnel than the one the Hub uses now: to keep this domain, paste a new token for the same tunnel; to use another tunnel, type a new domain too")
	// ErrChangeUnderWay means another change has not ended yet.
	ErrChangeUnderWay = errors.New("another change of the Tunnel is under way: finish it or call it off first")
	// ErrNoChangeYet means no change was asked for since the Hub started.
	ErrNoChangeYet = errors.New("the Tunnel has not been changed since the Hub started")
	// ErrNotUnderWay means there is no change to call off.
	ErrNotUnderWay = errors.New("no change of the Tunnel can be called off now")
	// ErrBadChangeLink means a change's link is unknown, used, or for a
	// change that is over, or was followed at another address than the
	// Hub's under the changed Tunnel.
	ErrBadChangeLink = errors.New("this link was already used, is too old, or is not for this address: start the change again")
	// ErrChangeConnecting means a change's link was followed before the
	// new token connected.
	ErrChangeConnecting = errors.New("the new tunnel is still connecting: try again in a moment")
	// ErrChangeCalledOff means the change was called off, or another took
	// its place, before its token connected.
	ErrChangeCalledOff = errors.New("the change was called off")
	// ErrNotAllMoved means a change to a new domain is saved and the Hub is
	// there, but some Apps are not at their new addresses yet.
	ErrNotAllMoved = errors.New("the new domain is saved, but not every App could be moved to it: the Hub tries again when it restarts")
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
	// wasConnected says the saved Tunnel was connected before the change.
	wasConnected bool
	// connectAnyway runs cloudflared again even with the token it had, as
	// Tunnel Repair does. grace is how long to wait before replacing it.
	connectAnyway bool
	grace         time.Duration
	// cause is why the change failed, under Service.cmu.
	cause error
	// connected closes once the change is verifying, ended once it is over
	// without being saved and the Hub is as it was.
	connected, ended chan struct{}
}

// reconnects says whether the change replaces cloudflared.
func (c *change) reconnects() bool { return c.connectAnyway || c.next.token != c.prev.token }
func (c *change) newDomain() bool  { return c.next.domain != c.prev.domain }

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
// see CurrentChange and FinishChange. The caller checks that an Admin asks.
func (s *Service) StartChange(ctx context.Context, pastedToken, typedDomain string) (Change, string, error) {
	c, link, err := s.startChange(ctx, pastedToken, typedDomain, false)
	if err != nil {
		return Change{}, "", err
	}
	return s.snapshot(c), link, nil
}

// startChange is StartChange, and the start of Repair: a repair needs a
// token, tries it even if it is the saved one, and at once, since its
// answer does not leave through the Tunnel.
func (s *Service) startChange(ctx context.Context, pastedToken, typedDomain string, repair bool) (*change, string, error) {
	// Before waiting for mu, which a change holds while it connects.
	if c, err := s.CurrentChange(); err == nil && c.underWay() {
		return nil, "", ErrChangeUnderWay
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok, err := s.load(ctx)
	if err != nil {
		return nil, "", err
	}
	if !ok || !cur.verified || cur.domain == "" {
		return nil, "", ErrNotSetUp
	}
	next, err := changed(cur, pastedToken, typedDomain, repair)
	if err != nil {
		return nil, "", err
	}
	link := newSecret()
	c := &change{
		Change: Change{State: ChangeConnecting, Domain: next.domain, TunnelID: next.tunnelID},
		next:   next, prev: cur, linkHash: hash(link),
		connectAnyway: repair, wasConnected: s.cfg.Connector.Ready(ctx),
		connected: make(chan struct{}), ended: make(chan struct{}),
	}
	if !repair {
		c.grace = answerGrace
	}
	c.ctx, c.stop = context.WithCancel(context.Background())
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.change != nil && s.change.underWay() {
		c.stop()
		return nil, "", ErrChangeUnderWay
	}
	s.change = c
	go s.connectChange(c)
	return c, link, nil
}

// changed is cur with the pasted token and typed domain, each kept if
// empty; a repair must bring a token, and may bring the one cur has.
// Another tunnel needs another domain too, except in a repair: the old
// tunnel may be gone for good, and its domain must not be lost with it.
func changed(cur saved, pastedToken, typedDomain string, repair bool) (saved, error) {
	next := cur
	if repair || strings.TrimSpace(pastedToken) != "" {
		tok, err := ParseToken(pastedToken)
		if err != nil {
			return saved{}, err
		}
		next.token, next.tunnelID = tok.Value, tok.TunnelID
	}
	if strings.TrimSpace(typedDomain) != "" {
		domain, err := ParseDomain(typedDomain)
		if err != nil {
			return saved{}, err
		}
		next.domain = domain
	}
	if !repair && next.token == cur.token && next.domain == cur.domain {
		return saved{}, ErrNoChange
	}
	if !repair && next.tunnelID != cur.tunnelID && next.domain == cur.domain {
		return saved{}, ErrOtherTunnel
	}
	return next, nil
}

// connectChange takes change c from connecting to verifying, or ends it.
func (s *Service) connectChange(c *change) {
	if c.reconnects() {
		time.Sleep(c.grace)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.ctx.Err() != nil {
		return // called off meanwhile
	}
	c.touched = true
	if c.reconnects() {
		if err := s.check(c.ctx, c.next.token); err != nil {
			var check *CheckError
			if !errors.As(err, &check) && c.ctx.Err() == nil {
				s.cfg.Log.Error("connecting a changed Tunnel", "err", err)
				err = errors.New("the new tunnel could not be started; try again")
			}
			s.endChange(c, ChangeFailed, err, 0)
			return
		}
	}
	if c.newDomain() {
		if err := s.cfg.Trial(c.ctx, c.next.domain); err != nil {
			s.cfg.Log.Error("serving the Hub at a changed Tunnel's domain", "err", err)
			s.endChange(c, ChangeFailed, errors.New("the Hub could not be served at the new domain; try again"), 0)
			return
		}
	}
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if c.State != ChangeConnecting {
		return // called off meanwhile
	}
	c.State, c.Expires = ChangeVerifying, time.Now().Add(s.cfg.SetupTokenLifetime)
	close(c.connected)
	time.AfterFunc(s.cfg.SetupTokenLifetime, func() {
		s.endChange(c, ChangeExpired, errors.New("no browser reached the Hub through the changed Tunnel in time; check its routes in the Cloudflare dashboard"), 0)
	})
}

// endChange ends change c without saving it, unless it is past that, and
// reports whether it did. In the background, after grace, it puts the Hub
// back as it was; only then is the change's state outcome.
func (s *Service) endChange(c *change, outcome ChangeState, cause error, grace time.Duration) bool {
	if !s.advance(c, ChangeUndoing, ChangeConnecting, ChangeVerifying) {
		return false
	}
	c.stop()
	go func() {
		time.Sleep(grace)
		s.mu.Lock()
		defer s.mu.Unlock()
		var says []string
		if cause != nil {
			says = append(says, cause.Error())
		}
		if err := s.undo(context.Background(), c); err != nil {
			s.cfg.Log.Error("putting the Tunnel back as it was", "err", err)
			says = append(says, "the Tunnel did not come back as it was before the change")
		}
		s.cmu.Lock()
		defer s.cmu.Unlock()
		c.State, c.Error, c.cause = outcome, strings.Join(says, "; "), cause
		var check *CheckError
		if errors.As(cause, &check) {
			c.Logs = check.Logs
		}
		close(c.ended)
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
	if c.reconnects() {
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
		// A Tunnel that was down already need not connect now.
		if err == nil && c.wasConnected {
			err = s.waitReady(ctx)
		}
		errs = append(errs, err)
	}
	if c.newDomain() {
		errs = append(errs, s.cfg.Trial(ctx, ""))
	}
	return errors.Join(errs...)
}

// snapshot is change c as it is now.
func (s *Service) snapshot(c *change) Change {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return c.Change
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
	if c == nil || !s.endChange(c, ChangeCancelled, ErrChangeCalledOff, answerGrace) {
		return Change{}, ErrNotUnderWay
	}
	return s.snapshot(c), nil
}

// FinishChange takes the one-time token of a change's link, which a
// browser brought to host through the Tunnel (the caller checks it came
// through the Tunnel). host must be the Hub's address under the changed
// Tunnel, which proves its routes work: the change is then saved and the
// link used up; anything else is ErrBadChangeLink. For a new domain every
// session and token ends with the save, and the rest of the Hub is told
// (Config.Apply); Apps that take long to move go on doing so after the
// answer. With ErrNotAllMoved the change is saved all the same, and Status
// holds.
func (s *Service) FinishChange(ctx context.Context, link, host string) (Status, error) {
	ctx = context.WithoutCancel(ctx)
	c, err := s.arriveForChange(link, host)
	if err != nil {
		return Status{}, err
	}
	if err := s.saveChange(ctx, c); err != nil {
		// Nothing was saved: end the change as any other that failed.
		s.advance(c, ChangeVerifying, ChangeMoving)
		s.endChange(c, ChangeFailed, errors.New("the change could not be saved; try again"), answerGrace)
		return Status{}, err
	}
	c.stop()
	if !c.newDomain() {
		s.advance(c, ChangeDone, ChangeMoving)
		return c.next.status(s.cfg.Connector.Ready(ctx)), nil
	}
	moved := make(chan error, 1)
	go func() { moved <- s.moveTo(ctx, c) }()
	select {
	case err = <-moved:
	case <-time.After(moveWait):
	}
	return c.next.status(s.cfg.Connector.Ready(ctx)), err
}

// moveTo tells the rest of the Hub the domain change c saved. The change is
// done then, whatever came of it: ErrNotAllMoved if something is left.
func (s *Service) moveTo(ctx context.Context, c *change) error {
	err := s.cfg.Apply(ctx, c.next.domain)
	if err != nil {
		s.cfg.Log.Error("moving the Hub to a new domain", "err", err)
		err = ErrNotAllMoved
	}
	// Only now: until then the trial is what serves the new address.
	if terr := s.cfg.Trial(ctx, ""); terr != nil {
		s.cfg.Log.Error("ending the trial of a new domain", "err", terr)
	}
	s.cmu.Lock()
	defer s.cmu.Unlock()
	c.State = ChangeDone
	if err != nil {
		c.Error = err.Error()
	}
	return err
}

// arriveForChange uses up the change's link: it takes the change from
// verifying to moving if link and host are right.
func (s *Service) arriveForChange(link, host string) (*change, error) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	s.cmu.Lock()
	defer s.cmu.Unlock()
	c := s.change
	if c == nil || subtle.ConstantTimeCompare(c.linkHash, hash(link)) != 1 {
		return nil, ErrBadChangeLink
	}
	if c.State == ChangeConnecting {
		return nil, ErrChangeConnecting
	}
	if c.State != ChangeVerifying || !strings.EqualFold(host, HubHost(c.next.domain)) {
		return nil, ErrBadChangeLink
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
	err := pgx.BeginFunc(ctx, s.cfg.DB, func(tx pgx.Tx) error {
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
	if err == nil {
		// A browser came through it, so the Tunnel now saved is up, and
		// Tunnel Repair closes.
		s.observe(true)
	}
	return err
}
