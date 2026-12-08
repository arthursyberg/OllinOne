// Package pairing is how a User connects a phone's Sister App to one App:
// the Hub shows a QR code holding its address and a one-time code bound to
// that User and App, valid five minutes. The Sister App trades the code
// for a refresh token of the Hub's OpenID Connect Provider, scoped to that
// App and bound to a device the Hub registers for it. Every Sister App
// connects this way and no other.
//
// Each User sees their connected phones (devices) and may disconnect one,
// as may an Admin; disconnecting deletes the device, which revokes every
// token it holds at once.
package pairing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CodeLifetime is how long a Pairing code works.
const CodeLifetime = 5 * time.Minute

// MaxDeviceName is the longest device name a Sister App may give, in
// characters.
const MaxDeviceName = 100

var (
	// ErrNoSisterApp means the App is not installed or has no Sister App.
	ErrNoSisterApp = errors.New("pairing: this App has no Sister App")
	// ErrCodeInvalid means a code is unknown, expired or already used.
	ErrCodeInvalid = errors.New("this pairing code has expired or was already used; make a new one on the Hub")
	// ErrBadDeviceName means the Sister App gave no usable device name.
	ErrBadDeviceName = errors.New("the phone must give a name of 1 to 100 characters")
	// ErrNotFound means no such User or device.
	ErrNotFound = errors.New("pairing: no such User or device")
)

// Tokens issues a Sister App's tokens: the Hub's OpenID Connect Provider.
type Tokens interface {
	// Issuer is the Provider's issuer URL.
	Issuer() string
	// IssuePhoneToken issues the first refresh token of a Sister App
	// paired as userID for appID on device deviceID, inside tx.
	IssuePhoneToken(ctx context.Context, tx pgx.Tx, appID string, userID, deviceID int64) (string, error)
}

// Pairing issues Pairing codes, trades them for tokens and keeps the list
// of connected devices.
type Pairing struct {
	db       *pgxpool.Pool
	tokens   Tokens
	clientID func(appID string) string
}

// New returns Pairing over the Hub's database. clientID names the client
// a paired Sister App of an App uses at the Provider's token endpoint.
func New(db *pgxpool.Pool, tokens Tokens, clientID func(appID string) string) *Pairing {
	return &Pairing{db: db, tokens: tokens, clientID: clientID}
}

// Code is a one-time Pairing code for the QR code the Hub shows.
type Code struct {
	Code      string
	AppID     string
	ExpiresAt time.Time
}

// URI is what the QR code holds: the Hub's address (such as
// https://hub.home.arpa), the App and the code, as
// ollinone://pair?hub=<address>&app=<App id>&code=<code>.
func (c Code) URI(hubURL string) string {
	q := url.Values{"hub": {hubURL}, "app": {c.AppID}, "code": {c.Code}}
	return "ollinone://pair?" + q.Encode()
}

// Start issues a Pairing code for userID and appID, replacing any code the
// User still had for the App.
func (p *Pairing) Start(ctx context.Context, userID int64, appID string) (Code, error) {
	code := newSecret()
	c := Code{Code: code, AppID: appID}
	err := pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		// Forget codes nobody used.
		if _, err := tx.Exec(ctx, `DELETE FROM pairing_codes WHERE expires_at < now()`); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `INSERT INTO pairing_codes (code_hash, user_id, app_id, expires_at)
			SELECT $1, $2, id, now() + make_interval(secs => $4) FROM apps
			WHERE id = $3 AND state = 'installed' AND sister_app IS NOT NULL
			ON CONFLICT (user_id, app_id) DO UPDATE SET code_hash = EXCLUDED.code_hash,
				created_at = now(), expires_at = EXCLUDED.expires_at
			RETURNING expires_at`, hash(code), userID, appID, CodeLifetime.Seconds()).Scan(&c.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSisterApp
		}
		return err
	})
	if err != nil {
		return Code{}, err
	}
	return c, nil
}

// Connected is what a Sister App gets for a Pairing code: who it is
// signed in as, and how to get access tokens from then on.
type Connected struct {
	DeviceID int64
	AppID    string
	Username string
	// Issuer is the Provider the Sister App refreshes its tokens at, as
	// the client ClientID, with no secret.
	Issuer       string
	ClientID     string
	RefreshToken string
}

// Exchange uses up a Pairing code: it registers the phone as a device of
// the code's User, named deviceName, and issues its refresh token. A code
// works once, and not after it expires.
func (p *Pairing) Exchange(ctx context.Context, code, deviceName string) (Connected, error) {
	deviceName = strings.TrimSpace(deviceName)
	if n := utf8.RuneCountInString(deviceName); n == 0 || n > MaxDeviceName {
		return Connected{}, ErrBadDeviceName
	}
	if code == "" {
		return Connected{}, ErrCodeInvalid
	}
	var c Connected
	var userID int64
	err := pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		// The code goes whether it still works or not.
		var live bool
		err := tx.QueryRow(ctx, `DELETE FROM pairing_codes WHERE code_hash = $1
			RETURNING user_id, app_id, expires_at > now()`, hash(code)).Scan(&userID, &c.AppID, &live)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCodeInvalid
		}
		if err != nil {
			return err
		}
		if !live {
			return errExpired
		}
		err = tx.QueryRow(ctx, `INSERT INTO devices (user_id, app_id, name)
			SELECT $1, a.id, $3 FROM apps a WHERE a.id = $2 AND a.state = 'installed' AND a.sister_app IS NOT NULL
			RETURNING id, (SELECT username FROM users WHERE id = $1)`, userID, c.AppID, deviceName).
			Scan(&c.DeviceID, &c.Username)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCodeInvalid
		}
		if err != nil {
			return err
		}
		c.RefreshToken, err = p.tokens.IssuePhoneToken(ctx, tx, c.AppID, userID, c.DeviceID)
		return err
	})
	if errors.Is(err, errExpired) {
		// Used up all the same: the delete above must stick.
		if _, derr := p.db.Exec(ctx, `DELETE FROM pairing_codes WHERE code_hash = $1`, hash(code)); derr != nil {
			return Connected{}, derr
		}
		return Connected{}, ErrCodeInvalid
	}
	if err != nil {
		return Connected{}, err
	}
	c.Issuer = p.tokens.Issuer()
	c.ClientID = p.clientID(c.AppID)
	return c, nil
}

// errExpired rolls an exchange back when the code had expired.
var errExpired = errors.New("pairing: code expired")

// Device is a phone connected to one App by Pairing.
type Device struct {
	ID          int64
	AppID       string
	AppName     string
	Name        string
	ConnectedAt time.Time
	LastSeenAt  time.Time
}

// Devices lists the phones username has connected, most recently used
// first.
func (p *Pairing) Devices(ctx context.Context, username string) ([]Device, error) {
	var exists bool
	if err := p.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE username = $1)`, username).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := p.db.Query(ctx, `SELECT d.id, d.app_id, a.name, d.name, d.connected_at, d.last_seen_at
		FROM devices d JOIN users u ON u.id = d.user_id JOIN apps a ON a.id = d.app_id
		WHERE u.username = $1 ORDER BY d.last_seen_at DESC, d.id DESC`, username)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Device, error) {
		var d Device
		err := r.Scan(&d.ID, &d.AppID, &d.AppName, &d.Name, &d.ConnectedAt, &d.LastSeenAt)
		return d, err
	})
}

// Disconnect removes one of username's devices; every token it holds
// stops working at once.
func (p *Pairing) Disconnect(ctx context.Context, username string, deviceID int64) error {
	tag, err := p.db.Exec(ctx, `DELETE FROM devices d USING users u
		WHERE d.user_id = u.id AND u.username = $1 AND d.id = $2`, username, deviceID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// newSecret returns a random 256-bit code: a QR code holds it, so nobody
// types it, and it cannot be guessed in its five minutes.
func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails: crypto/rand panics itself on failure
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
