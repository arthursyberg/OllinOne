// Package notices is Notices: messages from the Hub to Apps. The only
// notice is User Deletion (ADR 0007): once a deleted User's undo window
// ends, every App is told to erase everything of theirs, keeping only
// items shared with others, credited to "deleted user".
//
// A notice is a signed HTTPS POST to the notice endpoint the App's
// package declares, sent through Caddy to the App's own address. The Hub
// signs the body with an Ed25519 key it makes at first start; every App
// receives the public half at install, in OLLINONE_NOTICE_KEY. The App
// acknowledges by answering 2xx once it has acted; until then the Hub
// retries with backoff. Notices for Uninstalled Apps wait, and are
// delivered before the App is next marked running. Restoring an App from
// a backup queues every deletion for it again, so a restore never brings
// a deleted User back.
package notices

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SignatureHeader carries the base64 Ed25519 signature of a notice's body.
const SignatureHeader = "OllinOne-Signature"

// KeyEnv is the environment variable that gives every App the public key
// notices are signed with, base64.
const KeyEnv = "OLLINONE_NOTICE_KEY"

// TypeUserDeleted is the type of a User Deletion notice.
const TypeUserDeleted = "user.deleted"

// Notice is the body of a notice, as the App receives it.
type Notice struct {
	// ID names the notice; it is the same at every attempt and every
	// replay. An App must act on every notice it receives, even one whose
	// ID it has seen: a replay after a restore brings back data the App
	// erased before.
	ID string `json:"id"`
	// Type is what happened: TypeUserDeleted.
	Type string `json:"type"`
	// App is the id of the App it is meant for, so it is no use to any
	// other App.
	App string `json:"app"`
	// Subject is the deleted User's OIDC subject.
	Subject string `json:"subject"`
	// DeletedAt is when the Admin deleted the User; SentAt when this
	// attempt was sent.
	DeletedAt time.Time `json:"deletedAt"`
	SentAt    time.Time `json:"sentAt"`
}

// Config is how Notices reaches Apps and how patiently it retries.
type Config struct {
	// CaddyHTTPS is where the Hub reaches Caddy's HTTPS port; every
	// notice goes through it to the App's own address.
	CaddyHTTPS string
	// RootCA is the Hub's root certificate, which App addresses' chain to.
	RootCA *x509.Certificate
	// RetryMin is the wait after the first failed attempt; each further
	// failure doubles it, up to RetryMax.
	RetryMin, RetryMax time.Duration
}

// Notices queues, signs and delivers notices.
type Notices struct {
	cfg    Config
	db     *pgxpool.Pool
	key    ed25519.PrivateKey
	client *http.Client
	log    *slog.Logger
	// sending holds a *sync.Mutex per App id: deliveries to one App are
	// serialised, so a notice is never sent twice at once, while a slow
	// App holds up no other.
	sending sync.Map
}

// lockApp locks delivery to appID and returns the unlock.
func (n *Notices) lockApp(appID string) func() {
	m, _ := n.sending.LoadOrStore(appID, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// New returns Notices over the Hub's database, making its signing key on
// first start.
func New(ctx context.Context, cfg Config, db *pgxpool.Pool, log *slog.Logger) (*Notices, error) {
	key, err := loadOrCreateKey(ctx, db)
	if err != nil {
		return nil, err
	}
	if cfg.RetryMin <= 0 {
		cfg.RetryMin = 30 * time.Second
	}
	if cfg.RetryMax < cfg.RetryMin {
		cfg.RetryMax = max(cfg.RetryMin, time.Hour)
	}
	pool := x509.NewCertPool()
	if cfg.RootCA != nil {
		pool.AddCert(cfg.RootCA)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout: 30 * time.Second,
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
	return &Notices{cfg: cfg, db: db, key: key, client: client, log: log}, nil
}

// loadOrCreateKey reads the notice signing key from the Hub's database,
// making it on first start.
func loadOrCreateKey(ctx context.Context, db *pgxpool.Pool) (ed25519.PrivateKey, error) {
	_, fresh, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// Two Hubs starting at once must agree on one key.
	if _, err := db.Exec(ctx, `INSERT INTO notice_key (private_key) VALUES ($1) ON CONFLICT (id) DO NOTHING`,
		[]byte(fresh)); err != nil {
		return nil, fmt.Errorf("notices: storing the key: %w", err)
	}
	var key []byte
	if err := db.QueryRow(ctx, `SELECT private_key FROM notice_key`).Scan(&key); err != nil {
		return nil, fmt.Errorf("notices: reading the key: %w", err)
	}
	return ed25519.PrivateKey(key), nil
}

// PublicKey is the key Apps verify notices with, base64, as they receive
// it in KeyEnv.
func (n *Notices) PublicKey() string {
	return base64.StdEncoding.EncodeToString(n.key.Public().(ed25519.PublicKey))
}

// QueueDeletion queues a User Deletion notice of userID for every App that
// may hold their data: each installed App, and each Uninstalled one whose
// App Data is kept. It runs inside the transaction that erases the User.
func QueueDeletion(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO notice_deliveries (user_id, app_id)
		SELECT $1::bigint, id FROM apps UNION SELECT $1::bigint, id FROM uninstalled_apps
		ON CONFLICT DO NOTHING`, userID)
	return err
}

// Replay queues every erased User's deletion notice for appID again, as
// if it had never been acknowledged, and delivers them now if the App is
// installed. Run it after restoring the App's App Data from a backup,
// which may hold data of Users deleted since. A failed delivery is
// retried like any other.
func (n *Notices) Replay(ctx context.Context, appID string) error {
	_, err := n.db.Exec(ctx, `INSERT INTO notice_deliveries (user_id, app_id)
		SELECT user_id, $1 FROM user_deletions WHERE erased_at IS NOT NULL
		ON CONFLICT (user_id, app_id) DO UPDATE SET queued_at = now(), attempts = 0,
			next_attempt_at = now(), last_error = NULL, confirmed_at = NULL`, appID)
	if err != nil {
		return err
	}
	var installed bool
	if err := n.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM apps WHERE id = $1 AND state = 'installed')`,
		appID).Scan(&installed); err != nil || !installed {
		return err
	}
	return n.Deliver(ctx, appID)
}

// ErrUnconfirmed means an App did not acknowledge every notice it was
// sent.
var ErrUnconfirmed = errors.New("notices: the App did not confirm every User Deletion notice")

// Deliver sends appID every notice it has not yet acknowledged, now,
// whatever their backoff, and fails with ErrUnconfirmed if any is still
// unacknowledged. App Lifecycle calls it before marking an App running,
// so an App never serves data of a User deleted while it was Uninstalled.
func (n *Notices) Deliver(ctx context.Context, appID string) error {
	defer n.lockApp(appID)()
	due, err := n.pending(ctx, `d.app_id = $1`, appID)
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range due {
		if err := n.attempt(ctx, d); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrUnconfirmed, errors.Join(errs...))
	}
	return nil
}

// Run delivers notices whose next attempt is due to installed Apps, and
// first has erase erase every User whose undo window has ended, every
// interval until ctx ends.
func (n *Notices) Run(ctx context.Context, interval time.Duration, erase func(context.Context) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := erase(ctx); err != nil && ctx.Err() == nil {
			n.log.Warn("erasing deleted Users", "err", err)
		}
		if err := n.deliverDue(ctx); err != nil && ctx.Err() == nil {
			n.log.Warn("delivering notices", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// deliverDue sends every installed App the notices whose next attempt is
// due, each App in turn of its own, so one App that does not answer holds
// up no other.
func (n *Notices) deliverDue(ctx context.Context) error {
	due, err := n.pending(ctx, `a.state = 'installed' AND d.next_attempt_at <= now()`)
	if err != nil {
		return err
	}
	byApp := map[string][]delivery{}
	for _, d := range due {
		byApp[d.appID] = append(byApp[d.appID], d)
	}
	var wg sync.WaitGroup
	for appID, ds := range byApp {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer n.lockApp(appID)()
			for _, d := range ds {
				if ctx.Err() != nil {
					return
				}
				if err := n.attempt(ctx, d); err != nil {
					n.log.Info("an App has not confirmed a User Deletion yet", "app", appID, "attempt", d.attempts+1, "err", err)
				}
			}
		}()
	}
	wg.Wait()
	return nil
}

// delivery is one notice waiting for one installed App.
type delivery struct {
	userID    int64
	appID     string
	url       string
	deletedAt time.Time
	attempts  int
}

// pending returns the unconfirmed notices of Apps that have a record,
// filtered by where on notice_deliveries d and apps a.
func (n *Notices) pending(ctx context.Context, where string, args ...any) ([]delivery, error) {
	rows, err := n.db.Query(ctx, `SELECT d.user_id, d.app_id, 'https://' || a.host || coalesce(a.notice_endpoint, ''),
			a.notice_endpoint IS NOT NULL, u.deleted_at, d.attempts
		FROM notice_deliveries d
		JOIN apps a ON a.id = d.app_id
		JOIN user_deletions u ON u.user_id = d.user_id
		WHERE d.confirmed_at IS NULL AND `+where+`
		ORDER BY d.next_attempt_at, d.user_id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (delivery, error) {
		var d delivery
		var hasEndpoint bool
		err := r.Scan(&d.userID, &d.appID, &d.url, &hasEndpoint, &d.deletedAt, &d.attempts)
		if err == nil && !hasEndpoint {
			d.url = ""
		}
		return d, err
	})
}

// attempt sends one notice and records how it went.
func (n *Notices) attempt(ctx context.Context, d delivery) error {
	sendErr := n.send(ctx, d)
	if sendErr == nil {
		_, err := n.db.Exec(ctx, `UPDATE notice_deliveries SET attempts = attempts + 1, last_error = NULL,
			confirmed_at = now() WHERE user_id = $1 AND app_id = $2`, d.userID, d.appID)
		return err
	}
	wait := n.backoff(d.attempts + 1)
	_, err := n.db.Exec(ctx, `UPDATE notice_deliveries SET attempts = attempts + 1, last_error = $3,
		next_attempt_at = now() + make_interval(secs => $4) WHERE user_id = $1 AND app_id = $2`,
		d.userID, d.appID, truncate(sendErr.Error(), 500), wait.Seconds())
	return errors.Join(sendErr, err)
}

// backoff is how long to wait after the attempts-th failed attempt.
func (n *Notices) backoff(attempts int) time.Duration {
	wait := n.cfg.RetryMin
	for i := 1; i < attempts && wait < n.cfg.RetryMax; i++ {
		wait *= 2
	}
	return min(wait, n.cfg.RetryMax)
}

// send POSTs one signed notice to the App and reports whether it
// acknowledged it.
func (n *Notices) send(ctx context.Context, d delivery) error {
	if d.url == "" {
		return errors.New("the App declares no notice endpoint; install it again to pick its endpoint up")
	}
	subject := strconv.FormatInt(d.userID, 10)
	body, err := json.Marshal(Notice{
		ID: TypeUserDeleted + "/" + subject, Type: TypeUserDeleted, App: d.appID,
		Subject: subject, DeletedAt: d.deletedAt.UTC(), SentAt: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(ed25519.Sign(n.key, body)))
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("the App answered %s", resp.Status)
	}
	return nil
}

// AppNotice is how one App stands with one User Deletion notice.
type AppNotice struct {
	AppID   string
	AppName string
	// Installed is false for an Uninstalled App, whose notice waits until
	// it is installed again.
	Installed   bool
	Attempts    int
	LastError   string
	NextAttempt time.Time
	ConfirmedAt *time.Time
}

// Status returns, for each erased User by id, how every App stands with
// their notice.
func (n *Notices) Status(ctx context.Context) (map[int64][]AppNotice, error) {
	rows, err := n.db.Query(ctx, `SELECT d.user_id, d.app_id, coalesce(a.name, ua.name, d.app_id),
			coalesce(a.state = 'installed', false), d.attempts, coalesce(d.last_error, ''),
			d.next_attempt_at, d.confirmed_at
		FROM notice_deliveries d
		LEFT JOIN apps a ON a.id = d.app_id
		LEFT JOIN uninstalled_apps ua ON ua.id = d.app_id
		ORDER BY 3, d.app_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]AppNotice{}
	for rows.Next() {
		var id int64
		var a AppNotice
		if err := rows.Scan(&id, &a.AppID, &a.AppName, &a.Installed, &a.Attempts, &a.LastError,
			&a.NextAttempt, &a.ConfirmedAt); err != nil {
			return nil, err
		}
		out[id] = append(out[id], a)
	}
	return out, rows.Err()
}

// Verify reports whether signature (base64, from SignatureHeader) is the
// Hub's signature of body under publicKey (base64, from KeyEnv). It is
// what an App written in Go does on receiving a notice.
func Verify(publicKey, signature string, body []byte) bool {
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key), body, sig)
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
