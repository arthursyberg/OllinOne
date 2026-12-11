// Package pairing is how a User's phone finds the Hub, and the list of
// the phones connected to each App.
//
// The Hub shows a QR code that only says which Hub and which App it is for
// (URI): it holds no secret, never runs out and is the same for every User.
// The Sister App that scanned it, or whose User typed the Hub's address,
// then sends the User to sign in at the Hub through its OpenID Connect
// Provider, which registers the phone as a device (see
// internal/oidcprovider). Every Sister App connects this way and no other.
//
// Each User sees their connected phones (devices) and may disconnect one,
// as may an Admin; disconnecting deletes the device, which revokes every
// token it holds at once.
package pairing

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound means no such User or device.
var ErrNotFound = errors.New("pairing: no such User or device")

// URI is what the QR code that connects a phone to appID holds: the Hub's
// address hub, such as https://hub.example.com, and the App's id, as
// ollinone://pair?hub=<address>&app=<App id>.
func URI(hub, appID string) string {
	return "ollinone://pair?hub=" + url.QueryEscape(hub) + "&app=" + url.QueryEscape(appID)
}

// Pairing keeps the list of connected devices.
type Pairing struct{ db *pgxpool.Pool }

// New returns Pairing over the Hub's database.
func New(db *pgxpool.Pool) *Pairing { return &Pairing{db: db} }

// Device is a phone connected to one App by Pairing.
type Device struct {
	ID          int64
	AppID       string
	AppName     string
	Name        string
	ConnectedAt time.Time
	LastSeenAt  time.Time
}

// Devices lists username's connected phones that are still signed in,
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
