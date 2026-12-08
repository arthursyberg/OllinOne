package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/secrets"
)

// Errors Restore returns before it changes anything.
var (
	// ErrNoBackup means there is no backup with that id.
	ErrNoBackup = errNoSnapshot
	// ErrAppNotInBackup means the backup holds no App Data of the App.
	ErrAppNotInBackup = errors.New("backup: the backup holds no data of this App")
	// ErrNoAppData means the Hub has no App Data of the App to restore
	// into: it was never installed here, or its App Data was Purged.
	ErrNoAppData = errors.New("backup: the Hub has no data of this App to restore into; install it first")
)

// Restore puts one App's App Data back as it was in the backup with this
// id (or the start of it): its databases, its files and its secrets
// together, so they match each other. An installed App is stopped while
// that happens and started again after; the App Data of an Uninstalled
// App is restored where it is kept. Other Apps are not touched. It
// carries on even if ctx is cancelled once it starts.
func (b *Backup) Restore(ctx context.Context, backupID, appID string) error {
	return b.RestoreThrough(ctx, backupID, appID, b.apps.RestoreData)
}

// RestoreThrough is Restore with through taking the App down and up again
// around the restore, in place of App Lifecycle's RestoreData: rolling an
// update back starts the earlier version instead.
func (b *Backup) RestoreThrough(ctx context.Context, backupID, appID string, through RestoreFunc) error {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()

	snap, err := b.find(ctx, backupID)
	if err != nil {
		return err
	}
	if !slices.Contains(snap.Apps, appID) {
		return ErrAppNotInBackup
	}
	if err := b.restoreFrom(ctx, b.hubDisk(), snap, appID, through); err != nil {
		return err
	}
	// A whole-Hub restore that could not bring this App back said so.
	if b.alerts != nil {
		if err := b.alerts.Clear(ctx, alerts.RestoreFailed, appID); err != nil {
			b.log.Error("clearing an App's restore Alert", "app", appID, "err", err)
		}
	}
	return nil
}

// restoreFrom puts the App's App Data back as it was in snap, read from
// the attached repository r, through through.
func (b *Backup) restoreFrom(ctx context.Context, r repository, snap Snapshot, appID string, through RestoreFunc) error {
	inventory, err := b.data.Inventory(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(inventory, func(a provisioner.AppData) bool { return a.AppID == appID })
	if i < 0 {
		return ErrNoAppData
	}
	current := inventory[i]

	// The App's dumps and secrets come out of the backup first, before
	// the App is stopped.
	dir := filepath.Join(b.cfg.StagingDir, "restore")
	defer os.RemoveAll(dir)
	if err := resetDir(dir); err != nil {
		return err
	}
	stagingVolume, err := b.docker.hubVolume(ctx, b.cfg.StagingDir)
	if err != nil {
		return err
	}
	res, err := b.resticOn(ctx, r, []volumeMount{{Volume: stagingVolume, Subpath: "restore", Target: restoreMount}},
		"restore", snap.ID+":"+root+"/apps/"+appID+"/data", "--target", restoreMount)
	if err == nil {
		err = res.err("restore")
	}
	if err != nil {
		return err
	}
	saved, err := readSaved(dir)
	if err != nil {
		return err
	}
	backedUp, err := b.backedUpStorage(ctx, r, snap.ID, appID)
	if err != nil {
		return err
	}
	var info dataInfo
	if raw, err := os.ReadFile(filepath.Join(dir, "data.json")); err == nil {
		if err := json.Unmarshal(raw, &info); err != nil {
			return fmt.Errorf("backup: reading the backup's data.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err // backups from before data versions were kept have none
	}

	return through(ctx, appID, info.DataVersion, func(ctx context.Context) error {
		if err := b.secrets.Restore(ctx, appID, saved); err != nil {
			return err
		}
		if err := b.data.SetDataVersion(ctx, appID, info.DataVersion); err != nil {
			return err
		}
		for _, pg := range current.Postgres {
			dump := filepath.Join(dir, "postgres", pg.Name+".dump")
			if _, err := os.Stat(dump); errors.Is(err, os.ErrNotExist) {
				continue // the App did not have it then
			}
			if err := b.restorePostgres(ctx, pg, dump); err != nil {
				return fmt.Errorf("backup: database %s: %w", pg.Name, err)
			}
		}
		for _, rd := range current.Redis {
			if b.valkey == nil {
				return fmt.Errorf("backup: the App has a Redis database, but the Hub has no Redis")
			}
			file := filepath.Join(dir, "redis", rd.Name+".records")
			f, err := os.Open(file)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			err = restoreRedis(ctx, b.valkey, rd.Index, f)
			f.Close()
			if err != nil {
				return fmt.Errorf("backup: Redis database %s: %w", rd.Name, err)
			}
		}
		for _, st := range current.Storage {
			if !slices.Contains(backedUp, st.Name) {
				continue
			}
			res, err := b.resticOn(ctx, r, []volumeMount{{Volume: st.Volume, Target: targetMount}},
				"restore", snap.ID+":"+root+"/apps/"+appID+"/files/"+st.Name, "--target", targetMount, "--delete")
			if err == nil {
				err = res.err("restore")
			}
			if err != nil {
				return fmt.Errorf("backup: storage %s: %w", st.Name, err)
			}
		}
		return nil
	})
}

// find returns the backup with this id, or the only one it starts.
func (b *Backup) find(ctx context.Context, id string) (Snapshot, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return Snapshot{}, ErrNoBackup
	}
	snaps, err := b.list(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	var found []Snapshot
	for _, s := range snaps {
		if strings.HasPrefix(s.ID, id) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return Snapshot{}, ErrNoBackup
	}
	return found[0], nil
}

func readSaved(dir string) ([]secrets.Sealed, error) {
	b, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if err != nil {
		return nil, fmt.Errorf("backup: the App's secrets: %w", err)
	}
	var saved []secrets.Sealed
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, fmt.Errorf("backup: the App's secrets: %w", err)
	}
	return saved, nil
}

// backedUpStorage reads which storage areas of the App the backup holds,
// from its backup.json.
func (b *Backup) backedUpStorage(ctx context.Context, r repository, id, appID string) ([]string, error) {
	res, err := b.resticOn(ctx, r, nil, "dump", id, root+"/backup.json")
	if err == nil {
		err = res.err("dump")
	}
	if err != nil {
		return nil, err
	}
	var what contents
	if err := json.Unmarshal(res.Stdout, &what); err != nil {
		return nil, fmt.Errorf("backup: reading what the backup holds: %w", err)
	}
	for _, a := range what.Apps {
		if a.ID == appID {
			return a.Storage, nil
		}
	}
	return nil, ErrAppNotInBackup
}

// restorePostgres loads the dump into a new database owned by the App's
// role, as that role, and only once that succeeded puts it in place of the
// App's database. A failed load leaves the App's database as it was.
func (b *Backup) restorePostgres(ctx context.Context, pg provisioner.PostgresDB, dump string) error {
	staging := restoringName(pg.Database)
	tmp := pgx.Identifier{staging}.Sanitize()
	db := pgx.Identifier{pg.Database}.Sanitize()
	role := pgx.Identifier{pg.Role}.Sanitize()
	for _, stmt := range []string{
		`DROP DATABASE IF EXISTS ` + tmp + ` WITH (FORCE)`,
		`CREATE DATABASE ` + tmp + ` OWNER ` + role,
		`REVOKE ALL ON DATABASE ` + tmp + ` FROM PUBLIC`,
	} {
		if _, err := b.db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()
	err = b.docker.execIn(ctx, "postgres", b.pgEnv(),
		[]string{"pg_restore", "--username", b.pgUser(), "--dbname", staging, "--role", pg.Role,
			"--no-owner", "--no-acl", "--exit-on-error", "--single-transaction"},
		f, nil)
	if err != nil {
		_, derr := b.db.Exec(ctx, `DROP DATABASE IF EXISTS `+tmp+` WITH (FORCE)`)
		return errors.Join(err, derr)
	}
	for _, stmt := range []string{
		`DROP DATABASE IF EXISTS ` + db + ` WITH (FORCE)`,
		`ALTER DATABASE ` + tmp + ` RENAME TO ` + db,
	} {
		if _, err := b.db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// restoringName is the name of the database a dump is loaded into before
// it replaces database: within PostgreSQL's 63-byte limit.
func restoringName(database string) string {
	const suffix = "_restoring"
	if len(database) > 63-len(suffix) {
		database = database[:63-len(suffix)]
	}
	return database + suffix
}
