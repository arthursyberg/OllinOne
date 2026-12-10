// Package alerts is the Hub's single list of problems, shown to Admins in
// the Hub (the Hub sends no email or other notifications).
//
// Each Alert is one open problem, identified by its kind and its subject
// (what it concerns: an App's id, a disk, a backup destination). The
// module that noticed a problem raises it, and clears it itself once the
// problem is gone, so the list only ever shows what is wrong now. Raising
// a problem that is already open only updates its message.
package alerts

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kind is what went wrong. Modules that raise Alerts add their kinds here.
type Kind string

const (
	// AppUnhealthy: an App that should be running keeps failing its
	// health check, or keeps crashing. Subject: the App's id.
	AppUnhealthy Kind = "app_unhealthy"
	// DiskNearlyFull: the disk holding App Data is nearly full. Subject:
	// the disk.
	DiskNearlyFull Kind = "disk_nearly_full"
	// UpdateRolledBack: a Release failed to start and the Core went back
	// to the previous one. Subject: the failed Release's version.
	UpdateRolledBack Kind = "update_rolled_back"
	// UpdateRollbackFailed: a Release failed to start and the previous one
	// could not be started again. Subject: the failed Release's version.
	UpdateRollbackFailed Kind = "update_rollback_failed"
	// BackupFailed: the last backup to a Backup Destination failed.
	// Subject: the destination ("hub-disk", "external" or "bucket").
	BackupFailed Kind = "backup_failed"
	// BackupOverdue: no backup to a Backup Destination has succeeded for
	// over a day. Subject: the destination.
	BackupOverdue Kind = "backup_overdue"
	// TestRestoreFailed: the last integrity check of a Backup
	// Destination, or the test restore from it, failed. Subject: the
	// destination.
	TestRestoreFailed Kind = "test_restore_failed"
	// RestoreFailed: restoring a whole Hub could not bring an App, or its
	// kept App Data, back. Subject: the App's id. A later restore of that
	// App clears it.
	RestoreFailed Kind = "restore_failed"
	// TunnelDown: the Tunnel has been disconnected from Cloudflare for
	// longer than Tunnel Repair waits, so nobody can reach the Hub.
	// Subject: "tunnel".
	TunnelDown Kind = "tunnel_down"
)

// Alert is one open problem.
type Alert struct {
	Kind    Kind
	Subject string
	// Message tells an Admin what is wrong, in plain words.
	Message string
	// RaisedAt is when the problem was first seen; UpdatedAt when it was
	// last raised again.
	RaisedAt  time.Time
	UpdatedAt time.Time
}

// Alerts is the list, kept in the Hub's own database.
type Alerts struct{ db *pgxpool.Pool }

// New returns the Alerts list kept in db.
func New(db *pgxpool.Pool) *Alerts { return &Alerts{db: db} }

// Raise opens an Alert, or updates the message of the open one with the
// same kind and subject.
func (a *Alerts) Raise(ctx context.Context, kind Kind, subject, message string) error {
	_, err := a.db.Exec(ctx, `INSERT INTO alerts (kind, subject, message) VALUES ($1, $2, $3)
		ON CONFLICT (kind, subject) DO UPDATE SET message = EXCLUDED.message, updated_at = now()`,
		kind, subject, message)
	return err
}

// Clear closes the Alert of this kind and subject, if one is open.
func (a *Alerts) Clear(ctx context.Context, kind Kind, subject string) error {
	_, err := a.db.Exec(ctx, `DELETE FROM alerts WHERE kind = $1 AND subject = $2`, kind, subject)
	return err
}

// ClearAllBut closes every Alert of this kind whose subject is not in
// keep: for a module that checks all its subjects at once.
func (a *Alerts) ClearAllBut(ctx context.Context, kind Kind, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	_, err := a.db.Exec(ctx, `DELETE FROM alerts WHERE kind = $1 AND NOT subject = ANY($2)`, kind, keep)
	return err
}

// List returns the open Alerts, oldest first.
func (a *Alerts) List(ctx context.Context) ([]Alert, error) {
	rows, err := a.db.Query(ctx, `SELECT kind, subject, message, raised_at, updated_at FROM alerts
		ORDER BY raised_at, kind, subject`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alert, error) {
		var x Alert
		return x, r.Scan(&x.Kind, &x.Subject, &x.Message, &x.RaisedAt, &x.UpdatedAt)
	})
}
