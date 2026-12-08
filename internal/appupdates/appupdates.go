// Package appupdates offers Admins new versions of installed Apps and
// applies one only when an Admin approves it.
//
// An App is offered the newest version that the Source it was installed
// from lists, when that is newer than the one it runs: an App from the
// Official Source is only ever offered versions the Official Source
// lists, which the OllinOne team reviewed. Nothing updates on its own.
//
// Applying an update backs up the App's App Data first (a PreUpdate
// backup), then moves the App to the new version. Rolling the update back
// restores that backup and starts the version it replaced again, so App
// Data and version go back together. An update that fails to start is
// rolled back the same way at once.
//
// A version whose data version is lower than that of the App's App Data
// is never applied: it cannot read data a newer version wrote.
package appupdates

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/backup"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Offer is a new version of an installed App, waiting for an Admin.
type Offer struct {
	AppID string
	Name  string
	// From is the version the App runs; To, the version offered.
	From, To string
	// Changes is what the new version's package says changed.
	Changes string
	Source  sources.Name
}

// RollbackPoint is what rolling an App back returns it to: the version
// its last update replaced, and the backup taken just before.
type RollbackPoint struct {
	Version   string
	BackupID  string
	UpdatedAt time.Time
}

// Errors Update and Rollback return before they change anything.
var (
	// ErrNoUpdate means the App's Source lists no newer version.
	ErrNoUpdate = errors.New("appupdates: the App's Source lists no newer version")
	// ErrVersionChanged means the Source now lists another version than
	// the one the Admin approved.
	ErrVersionChanged = errors.New("appupdates: the Source now offers another version than the one approved")
	// ErrNoRollback means the App has no update to roll back.
	ErrNoRollback = errors.New("appupdates: the App has no update to roll back")
)

// RefusedError means the new version's package failed the checker, or
// may not follow the version installed.
type RefusedError struct{ Problems []apppackage.Problem }

func (e *RefusedError) Error() string {
	return "appupdates: the new version was refused:\n" + apppackage.FormatProblems(e.Problems)
}

// FailedError means the update was applied but failed, and was rolled
// back: the App runs its earlier version on its App Data as backed up
// just before, unless RollbackErr says that failed too.
type FailedError struct {
	Err         error
	RollbackErr error
}

func (e *FailedError) Error() string {
	if e.RollbackErr != nil {
		return fmt.Sprintf("appupdates: the update failed (%v), and rolling it back failed too: %v", e.Err, e.RollbackErr)
	}
	return fmt.Sprintf("appupdates: the update failed and was rolled back: %v", e.Err)
}

func (e *FailedError) Unwrap() error { return e.Err }

// Apps is App Lifecycle as updates need it.
type Apps interface {
	List(ctx context.Context) ([]lifecycle.App, error)
	Manifest(ctx context.Context, appID string) (*apppackage.Manifest, error)
	Replace(ctx context.Context, appID string, m *apppackage.Manifest, while func(context.Context) error) (bool, error)
	PullImages(ctx context.Context, m *apppackage.Manifest) error
}

// Backups is the Backup module as updates need it.
type Backups interface {
	TakeBeforeUpdate(ctx context.Context, appID string) (backup.Snapshot, error)
	ForgetBeforeUpdate(ctx context.Context, appID, keep string) error
	RestoreThrough(ctx context.Context, backupID, appID string, through backup.RestoreFunc) error
}

// Shop is the Sources as updates need them.
type Shop interface {
	CheckIn(ctx context.Context, appID string, source sources.Name) (sources.Listing, []apppackage.Problem, error)
}

// DataVersions is the Data Provisioner as updates need it.
type DataVersions interface {
	CheckDataVersion(ctx context.Context, appID string, v apppackage.DataVersion) error
}

// Updates offers and applies App updates.
type Updates struct {
	db      *pgxpool.Pool
	shop    Shop
	apps    Apps
	backups Backups
	data    DataVersions
	log     *slog.Logger

	// mu serialises updates and rollbacks.
	mu sync.Mutex
}

// New returns Updates.
func New(db *pgxpool.Pool, shop Shop, apps Apps, backups Backups, data DataVersions, log *slog.Logger) *Updates {
	return &Updates{db: db, shop: shop, apps: apps, backups: backups, data: data, log: log}
}

// Offers lists the installed Apps with a newer version in their Source.
func (u *Updates) Offers(ctx context.Context) ([]Offer, error) {
	installed, err := u.apps.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Offer{}
	for _, a := range installed {
		o, err := u.offer(ctx, a)
		if err != nil {
			return nil, err
		}
		if o != nil {
			out = append(out, *o)
		}
	}
	return out, nil
}

// OfferFor returns the newer version on offer for an installed App, or
// nil.
func (u *Updates) OfferFor(ctx context.Context, appID string) (*Offer, error) {
	a, err := u.installed(ctx, appID)
	if err != nil {
		return nil, err
	}
	return u.offer(ctx, a)
}

func (u *Updates) offer(ctx context.Context, a lifecycle.App) (*Offer, error) {
	l, _, err := u.shop.CheckIn(ctx, a.ID, a.Source)
	if errors.Is(err, sources.ErrNotListed) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := l.Manifest
	if apppackage.CompareVersions(m.Version, a.Version) <= 0 {
		return nil, nil
	}
	return &Offer{AppID: a.ID, Name: m.Name, From: a.Version, To: m.Version, Changes: m.Changes, Source: l.Source}, nil
}

// Update moves an installed App to version, which its Source must list
// as its newest, newer than what the App runs. It backs the App up
// first; if that fails, nothing changes. If the new version then fails,
// it is rolled back and Update returns a *FailedError. It returns the
// App as it runs after, and the backup a rollback would restore.
func (u *Updates) Update(ctx context.Context, appID, version string) (lifecycle.App, backup.Snapshot, error) {
	ctx = context.WithoutCancel(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()

	a, err := u.installed(ctx, appID)
	if err != nil {
		return lifecycle.App{}, backup.Snapshot{}, err
	}
	l, problems, err := u.shop.CheckIn(ctx, appID, a.Source)
	if errors.Is(err, sources.ErrNotListed) {
		return lifecycle.App{}, backup.Snapshot{}, ErrNoUpdate
	}
	if err != nil {
		return lifecycle.App{}, backup.Snapshot{}, err
	}
	next := l.Manifest
	switch {
	case apppackage.CompareVersions(next.Version, a.Version) <= 0:
		return lifecycle.App{}, backup.Snapshot{}, ErrNoUpdate
	case next.Version != version:
		return lifecycle.App{}, backup.Snapshot{}, ErrVersionChanged
	case len(problems) > 0:
		return lifecycle.App{}, backup.Snapshot{}, &RefusedError{Problems: problems}
	}
	prev, err := u.apps.Manifest(ctx, appID)
	if err != nil {
		return lifecycle.App{}, backup.Snapshot{}, err
	}
	if prev != nil {
		if problems := apppackage.CheckUpgrade(prev, next); len(problems) > 0 {
			return lifecycle.App{}, backup.Snapshot{}, &RefusedError{Problems: problems}
		}
	}
	if err := u.data.CheckDataVersion(ctx, appID, next.DataVersion); err != nil {
		return lifecycle.App{}, backup.Snapshot{}, err
	}
	// Images first, so the backup is taken right before the App changes.
	if err := u.apps.PullImages(ctx, next); err != nil {
		return lifecycle.App{}, backup.Snapshot{}, err
	}

	snap, err := u.backups.TakeBeforeUpdate(ctx, appID)
	if errors.Is(err, backup.ErrNoAppData) {
		// An App that keeps no data has nothing to back up; rolling it
		// back only starts the earlier version again.
		err = nil
	}
	if err != nil {
		return lifecycle.App{}, backup.Snapshot{}, fmt.Errorf("appupdates: backing the App up before updating it: %w", err)
	}
	changed, err := u.apps.Replace(ctx, appID, next, nil)
	if err != nil && !changed {
		return lifecycle.App{}, backup.Snapshot{}, err
	}
	if err != nil {
		u.log.Error("App update failed; rolling it back", "app", appID, "to", next.Version, "err", err)
		failed := &FailedError{Err: err}
		if prev == nil {
			failed.RollbackErr = errors.New("the Hub did not keep the earlier version's package")
		} else {
			failed.RollbackErr = u.restore(ctx, appID, prev, snap.ID)
		}
		return lifecycle.App{}, backup.Snapshot{}, failed
	}
	keep := ""
	if prev != nil {
		raw, err := lifecycle.FormatManifest(prev)
		if err == nil {
			_, err = u.db.Exec(ctx, `INSERT INTO app_updates (app_id, previous_version, previous_manifest, backup_id)
				VALUES ($1, $2, $3, $4)
				ON CONFLICT (app_id) DO UPDATE SET previous_version = excluded.previous_version,
					previous_manifest = excluded.previous_manifest, backup_id = excluded.backup_id, updated_at = now()`,
				appID, prev.Version, raw, snap.ID)
		}
		if err != nil {
			return lifecycle.App{}, snap, fmt.Errorf("appupdates: the App was updated, but recording how to roll it back failed: %w", err)
		}
		keep = snap.ID
	}
	// Only the backup before this update can be rolled back to now.
	if err := u.backups.ForgetBeforeUpdate(ctx, appID, keep); err != nil {
		u.log.Warn("forgetting earlier pre-update backups", "app", appID, "err", err)
	}
	after, err := u.installed(ctx, appID)
	return after, snap, err
}

// RollbackPoint returns what rolling the App back returns it to, or nil
// when it has no update to roll back.
func (u *Updates) RollbackPoint(ctx context.Context, appID string) (*RollbackPoint, error) {
	var p RollbackPoint
	err := u.db.QueryRow(ctx, `SELECT previous_version, backup_id, updated_at FROM app_updates WHERE app_id = $1`,
		appID).Scan(&p.Version, &p.BackupID, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Rollback undoes the App's last update: it restores the backup taken
// just before it, App Data and secrets together, and starts the version
// the update replaced on it.
func (u *Updates) Rollback(ctx context.Context, appID string) (lifecycle.App, error) {
	ctx = context.WithoutCancel(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()

	if _, err := u.installed(ctx, appID); err != nil {
		return lifecycle.App{}, err
	}
	var raw, backupID string
	err := u.db.QueryRow(ctx, `SELECT previous_manifest, backup_id FROM app_updates WHERE app_id = $1`,
		appID).Scan(&raw, &backupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return lifecycle.App{}, ErrNoRollback
	}
	if err != nil {
		return lifecycle.App{}, err
	}
	prev, err := lifecycle.ParseManifest(raw)
	if err != nil {
		return lifecycle.App{}, err
	}
	if err := u.restore(ctx, appID, prev, backupID); err != nil {
		return lifecycle.App{}, err
	}
	if _, err := u.db.Exec(ctx, `DELETE FROM app_updates WHERE app_id = $1`, appID); err != nil {
		return lifecycle.App{}, err
	}
	return u.installed(ctx, appID)
}

// restore puts the App's App Data back from the backup and starts
// version prev on it.
func (u *Updates) restore(ctx context.Context, appID string, prev *apppackage.Manifest, backupID string) error {
	if backupID == "" {
		_, err := u.apps.Replace(ctx, appID, prev, func(context.Context) error { return nil })
		return err
	}
	return u.backups.RestoreThrough(ctx, backupID, appID,
		func(ctx context.Context, appID string, _ apppackage.DataVersion, restore func(context.Context) error) error {
			_, err := u.apps.Replace(ctx, appID, prev, restore)
			return err
		})
}

func (u *Updates) installed(ctx context.Context, appID string) (lifecycle.App, error) {
	apps, err := u.apps.List(ctx)
	if err != nil {
		return lifecycle.App{}, err
	}
	for _, a := range apps {
		if a.ID == appID {
			return a, nil
		}
	}
	return lifecycle.App{}, lifecycle.ErrNotInstalled
}
