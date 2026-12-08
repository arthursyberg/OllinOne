package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Uninstall and Purge.
//
// Uninstall removes what belongs to the App's installation: its record
// and settings (and with the record, its sign-in client), its route, its
// containers and network. Its App Data (databases, file storage and
// secrets) stays, shut so nothing can reach it, until the same App is
// installed again, which picks it back up, or an Admin Purges it. Purge is
// the only way the Hub destroys App Data.

// Errors Purge returns.
var (
	// ErrInstalled means the App is installed: Uninstall it first.
	ErrInstalled = errors.New("lifecycle: the App is installed; Uninstall it to Purge its App Data")
	// ErrNoKeptData means no App Data is kept for this App id.
	ErrNoKeptData = errors.New("lifecycle: no App Data is kept for this App")
)

// ErrUninstallIncomplete means the App is Uninstalled (its record is
// gone), but some of it could not be removed yet; the Hub finishes when it
// next starts. A Purge asked for with it was not attempted.
var ErrUninstallIncomplete = errors.New("lifecycle: the App was Uninstalled, but removing it fully failed; the Hub finishes when it next starts")

// PurgeFailedError means an Uninstall succeeded but the Purge asked for
// with it did not: the App Data is still kept and can be Purged later.
type PurgeFailedError struct{ Err error }

func (e *PurgeFailedError) Error() string {
	return "lifecycle: the App was Uninstalled, but Purging its App Data failed: " + e.Err.Error()
}

func (e *PurgeFailedError) Unwrap() error { return e.Err }

// KeptData is the App Data of an Uninstalled App, kept until it is
// installed again or Purged.
type KeptData struct {
	AppID string
	// Name is what the App was called when it was Uninstalled, or its id
	// when the Hub does not know.
	Name string
	// UninstalledAt is when, or zero when the Hub does not know.
	UninstalledAt time.Time
	// Bytes is the disk it takes, or -1 when it could not be measured.
	Bytes int64
}

// Uninstall removes an installed App and keeps its App Data, or destroys
// that too when purge is set. Like Install, it carries on even if ctx is
// cancelled once it starts. A Hub stopped halfway finishes the removal
// on its next start (Recover).
func (l *Lifecycle) Uninstall(ctx context.Context, appID string, purge bool) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	a, err := l.installed(ctx, appID)
	if err != nil {
		return err
	}
	// The record goes first: from then on the App is Uninstalled, and
	// anything left of it below is an orphan Recover removes.
	err = pgx.BeginFunc(ctx, l.db, func(tx pgx.Tx) error {
		// Its settings, and its sign-in client with every token issued
		// to it, go with it (ON DELETE CASCADE).
		if _, err := tx.Exec(ctx, `DELETE FROM apps WHERE id = $1 AND state = 'installed'`, appID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO uninstalled_apps (id, name) VALUES ($1, $2)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, uninstalled_at = now()`, appID, a.Name)
		return err
	})
	if err != nil {
		return err
	}
	errs := []error{
		l.syncRoutes(ctx, ""),
		l.docker.removeApp(ctx, appID),
		l.data.Release(ctx, appID),
	}
	if err := errors.Join(errs...); err != nil {
		// Purging now could fail halfway on volumes its containers still
		// use: the App Data stays kept, and can be Purged once it is.
		return fmt.Errorf("%w: %w", ErrUninstallIncomplete, err)
	}
	if purge {
		if err := l.purge(ctx, appID); err != nil {
			return &PurgeFailedError{Err: err}
		}
	}
	return nil
}

// Purge permanently destroys the App Data an Uninstalled App kept.
func (l *Lifecycle) Purge(ctx context.Context, appID string) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	var state string
	err := l.db.QueryRow(ctx, `SELECT state FROM apps WHERE id = $1`, appID).Scan(&state)
	switch {
	case err == nil:
		return ErrInstalled
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	kept, err := l.data.KeptApps(ctx)
	if err != nil {
		return err
	}
	for _, id := range kept {
		if id == appID {
			return l.purge(ctx, appID)
		}
	}
	return ErrNoKeptData
}

func (l *Lifecycle) purge(ctx context.Context, appID string) error {
	if err := l.data.Purge(ctx, appID); err != nil {
		return err
	}
	if _, err := l.db.Exec(ctx, `DELETE FROM uninstalled_apps WHERE id = $1`, appID); err != nil {
		return err
	}
	// The App's Restriction stays with its App Data (internal/restrictions)
	// and goes with it: an App installed after a Purge starts open to
	// every User.
	if _, err := l.db.Exec(ctx, `DELETE FROM app_restrictions WHERE app_id = $1`, appID); err != nil {
		return err
	}
	// Notices waiting for it are moot: nothing of any User's is left.
	_, err := l.db.Exec(ctx, `DELETE FROM notice_deliveries WHERE app_id = $1`, appID)
	return err
}

// KeptData lists the App Data kept for Apps that are not installed, with
// the disk each takes.
func (l *Lifecycle) KeptData(ctx context.Context) ([]KeptData, error) {
	ids, err := l.uninstalledWithData(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]KeptData, 0, len(ids))
	for _, id := range ids {
		k := KeptData{AppID: id, Name: id}
		var at *time.Time
		err := l.db.QueryRow(ctx, `SELECT name, uninstalled_at FROM uninstalled_apps WHERE id = $1`, id).Scan(&k.Name, &at)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if at != nil {
			k.UninstalledAt = *at
		}
		if k.Bytes, err = l.data.DataBytes(ctx, id); err != nil {
			// One unmeasured size must not hide the list, and its Purge.
			l.log.Warn("measuring kept App Data", "app", id, "err", err)
			k.Bytes = -1
		}
		out = append(out, k)
	}
	return out, nil
}

// HasKeptData reports whether installing the App would pick up App Data
// it kept.
func (l *Lifecycle) HasKeptData(ctx context.Context) (map[string]bool, error) {
	ids, err := l.uninstalledWithData(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// uninstalledWithData lists the Apps that are not installed but have
// kept App Data.
func (l *Lifecycle) uninstalledWithData(ctx context.Context) ([]string, error) {
	kept, err := l.data.KeptApps(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Query(ctx, `SELECT id FROM apps`)
	if err != nil {
		return nil, err
	}
	apps, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, id := range apps {
		present[id] = true
	}
	var out []string
	for _, id := range kept {
		if !present[id] {
			out = append(out, id)
		}
	}
	return out, nil
}
