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
	// ErrNotAllowed means the User is restricted out of the App.
	ErrNotAllowed = errors.New("you may not use this App; ask an Admin")
	// ErrNotFound means no such User or device.
	ErrNotFound = errors.New("pairing: no such User or device")
)

// Tokens issues a Sister App's tokens: the Hub's OpenID Connect Provider.
type Tokens interface {
	// HubURL is the Hub's address, such as https://hub.home.arpa, which
	// the QR code holds.
	HubURL() string
	// Issuer is the Provider's issuer URL.
	Issuer() string
	// PhoneClientID is the client a paired Sister App of appID uses at
	// the Provider's token endpoint, with no secret.
	PhoneClientID(appID string) string
	// IssuePhoneToken issues the first refresh token of a Sister App
	// paired as userID for appID on device deviceID, inside tx.
	IssuePhoneToken(ctx context.Context, tx pgx.Tx, appID string, userID, deviceID int64) (string, error)
}

// Restrictions say whether a User may use an App (see
// internal/restrictions).
type Restrictions interface {
	// Allowed asks through db: the pool or a transaction.
	Allowed(ctx context.Context, db queryRower, appID string, userID int64) (bool, error)
}

// queryRower is the pool or a transaction.
type queryRower = interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Pairing issues Pairing codes, trades them for tokens and keeps the list
// of connected devices.
type Pairing struct {
	db           *pgxpool.Pool
	tokens       Tokens
	restrictions Restrictions
	codeLifetime time.Duration
}

// New returns Pairing over the Hub's database, whose codes work for
// codeLifetime (five minutes on a real Hub). A User restricted out of an
// App cannot pair a phone with it; one restricted out later keeps the
// device listed, but the Provider refuses its tokens.
func New(db *pgxpool.Pool, tokens Tokens, restrictions Restrictions, codeLifetime time.Duration) *Pairing {
	return &Pairing{db: db, tokens: tokens, restrictions: restrictions, codeLifetime: codeLifetime}
}

func (p *Pairing) allowed(ctx context.Context, db queryRower, appID string, userID int64) error {
	ok, err := p.restrictions.Allowed(ctx, db, appID, userID)
	if err == nil && !ok {
		return ErrNotAllowed
	}
	return err
}

// Code is a one-time Pairing code for the QR code the Hub shows.
type Code struct {
	Code  string
	AppID string
	// Hub is the Hub's address the Sister App sends the code to.
	Hub       string
	ExpiresAt time.Time
}

// URI is what the QR code holds: the Hub's address, the App and the code,
// as ollinone://pair?hub=<address>&app=<App id>&code=<code>.
func (c Code) URI() string {
	q := url.Values{"hub": {c.Hub}, "app": {c.AppID}, "code": {c.Code}}
	return "ollinone://pair?" + q.Encode()
}

// Start issues a Pairing code for userID and appID, replacing any code the
// User still had for the App.
func (p *Pairing) Start(ctx context.Context, userID int64, appID string) (Code, error) {
	if err := p.allowed(ctx, p.db, appID, userID); err != nil {
		return Code{}, err
	}
	code := newSecret()
	c := Code{Code: code, AppID: appID, Hub: p.tokens.HubURL()}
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
			RETURNING expires_at`, hash(code), userID, appID, p.codeLifetime.Seconds()).Scan(&c.ExpiresAt)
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

// Paired is what a Sister App gets for a Pairing code: who it is signed
// in as, and how to get access tokens from then on.
type Paired struct {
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
func (p *Pairing) Exchange(ctx context.Context, code, deviceName string) (Paired, error) {
	deviceName = strings.TrimSpace(deviceName)
	if n := utf8.RuneCountInString(deviceName); n == 0 || n > MaxDeviceName {
		return Paired{}, ErrBadDeviceName
	}
	if code == "" {
		return Paired{}, ErrCodeInvalid
	}
	var c Paired
	var userID int64
	var live bool
	var refused error
	err := pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		// The code is used up whether it works or not: a refused one
		// commits its own removal.
		err := tx.QueryRow(ctx, `DELETE FROM pairing_codes WHERE code_hash = $1
			RETURNING user_id, app_id, expires_at > now()`, hash(code)).Scan(&userID, &c.AppID, &live)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCodeInvalid
		}
		if err != nil {
			return err
		}
		if !live {
			refused = ErrCodeInvalid
			return nil
		}
		// An Admin may have restricted the User out since the code was
		// shown.
		if err := p.allowed(ctx, tx, c.AppID, userID); err != nil {
			if errors.Is(err, ErrNotAllowed) {
				refused = err
				return nil
			}
			return err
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
	if err != nil {
		return Paired{}, err
	}
	if refused != nil {
		return Paired{}, refused
	}
	c.Issuer = p.tokens.Issuer()
	c.ClientID = p.tokens.PhoneClientID(c.AppID)
	return c, nil
}

// Device is a phone connected to one App by Pairing.
type Device struct {
	ID          int64
	AppID       string
	AppName     string
	Name        string
	ConnectedAt time.Time
	LastSeenAt  time.Time
}

// Devices lists the phones username has paired that can still sign in,
// most recently used first. A phone unused for as long as a refresh token
// lasts has lost its sign-in and is left out.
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
		WHERE u.username = $1 AND EXISTS (SELECT 1 FROM oidc_refresh_tokens t
			WHERE t.device_id = d.id AND t.expires_at > now())
		ORDER BY d.last_seen_at DESC, d.id DESC`, username)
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
