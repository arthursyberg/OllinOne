package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// The weekly test: for each destination, restic's integrity check, then a
// test restore of a sampled App from the latest backup there into a
// scratch area of the staging volume. The restore makes restic verify
// every file it wrote, and then the Hub checks what came back: each
// PostgreSQL dump loads into a scratch database, each Redis file reads to
// its end, the App's secrets open with the Hub's key, and every storage
// area restores into a scratch volume. Nothing restored this way reaches
// the App.

// HubState is the sample a test restore names when it restored the Hub's
// own state, for a backup that holds no App.
const HubState = "hub"

// scratchDatabase is the database a test restore loads dumps into.
const scratchDatabase = "ollinone_test_restore"

// TestResult is how the test of one destination went.
type TestResult struct {
	// Destination is its name.
	Destination string
	// App is the App test-restored, or HubState; empty when the
	// destination held no backup to test yet.
	App string
	// Err says what failed, or is nil.
	Err error
}

// TestRestore checks every destination and test-restores a sampled App
// from each now, recording each outcome and raising or clearing its
// "test restore failed" Alert. It carries on even if ctx is cancelled once
// it starts.
func (b *Backup) TestRestore(ctx context.Context) ([]TestResult, error) {
	return b.testRestore(context.WithoutCancel(ctx), false)
}

// testRestore tests every destination, or only those whose last test is
// older than TestEvery.
func (b *Backup) testRestore(ctx context.Context, onlyDue bool) ([]TestResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	repos, err := b.repositories(ctx)
	if err != nil {
		return nil, err
	}
	var results []TestResult
	for _, r := range repos {
		if onlyDue {
			var due bool
			err := b.db.QueryRow(ctx, `SELECT last_test_at IS NULL OR last_test_at < now() - make_interval(secs => $2)
				FROM backup_status WHERE repository = $1`, r.name, b.cfg.TestEvery.Seconds()).Scan(&due)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && !due {
				continue
			}
			if err != nil {
				b.log.Error("is a test restore due", "repository", r.name, "err", err)
				continue
			}
		}
		app, err := b.testRepositoryRestore(ctx, r)
		err = r.redact(err)
		results = append(results, TestResult{Destination: r.name, App: app, Err: err})
		if app == "" && err == nil {
			continue // nothing to test yet: test again after the next backup
		}
		b.recordTest(ctx, r, app, err)
	}
	return results, nil
}

// recordTest keeps how the test of r went and raises or clears its Alert.
func (b *Backup) recordTest(ctx context.Context, r repository, app string, failure error) {
	var msg *string
	if failure != nil {
		m := failure.Error()
		msg = &m
		b.log.Error("test restore failed", "repository", r.name, "app", app, "err", failure)
	}
	_, err := b.db.Exec(ctx, `UPDATE backup_status SET last_test_at = now(), last_test_app = $2, last_test_error = $3
		WHERE repository = $1`, r.name, app, msg)
	if failure == nil {
		err = errors.Join(err, b.alerts.Clear(ctx, alerts.TestRestoreFailed, r.name))
	} else {
		err = errors.Join(err, b.alerts.Raise(ctx, alerts.TestRestoreFailed, r.name,
			"The test restore from "+r.label+" failed: "+failure.Error()))
	}
	if err != nil {
		b.log.Error("recording a test restore's outcome", "err", err)
	}
}

// testRepositoryRestore checks r and test-restores a sampled App from its
// latest backup, answering what it restored.
func (b *Backup) testRepositoryRestore(ctx context.Context, r repository) (string, error) {
	if r.broken != nil {
		return "", r.broken
	}
	release, err := b.attach(ctx, r)
	if err != nil {
		return "", err
	}
	defer release()
	if _, err := b.resticOn(ctx, r, nil, "unlock"); err != nil {
		return "", err
	}
	snaps, err := b.listOn(ctx, r)
	if err != nil {
		return "", err
	}
	// The latest backup of everything: a PreUpdate backup holds one App.
	i := slices.IndexFunc(snaps, func(s Snapshot) bool { return s.Kind != PreUpdate })
	if i < 0 {
		return "", nil
	}
	latest := snaps[i]
	app := HubState
	if len(latest.Apps) > 0 {
		app = latest.Apps[rand.IntN(len(latest.Apps))]
	}
	res, err := b.resticOn(ctx, r, nil, "check")
	if err == nil {
		err = res.err("check")
	}
	if err != nil {
		return app, fmt.Errorf("backup: the integrity check failed: %w", err)
	}
	if err := b.testRestoreOne(ctx, r, latest, app); err != nil {
		return app, fmt.Errorf("backup: restoring %s from the backup of %s: %w", sampleName(app), latest.TakenAt.Format("2006-01-02 15:04 MST"), err)
	}
	return app, nil
}

func sampleName(app string) string {
	if app == HubState {
		return "the Hub's own state"
	}
	return app
}

// testRestoreOne restores app (or HubState) from the snapshot into the
// scratch area and checks what came back.
func (b *Backup) testRestoreOne(ctx context.Context, r repository, snap Snapshot, app string) error {
	dir := filepath.Join(b.cfg.StagingDir, "test-restore")
	defer os.RemoveAll(dir)
	if err := resetDir(dir); err != nil {
		return err
	}
	stagingVolume, err := b.docker.hubVolume(ctx, b.cfg.StagingDir)
	if err != nil {
		return err
	}
	from := root + "/hub"
	if app != HubState {
		from = root + "/apps/" + app + "/data"
	}
	res, err := b.resticOn(ctx, r, []volumeMount{{Volume: stagingVolume, Subpath: "test-restore", Target: restoreMount}},
		"restore", snap.ID+":"+from, "--target", restoreMount, "--verify")
	if err == nil {
		err = res.err("restore")
	}
	if err != nil {
		return err
	}
	if app == HubState {
		return b.checkHubState(ctx, dir)
	}
	res, err = b.resticOn(ctx, r, nil, "dump", snap.ID, root+"/backup.json")
	if err == nil {
		err = res.err("dump")
	}
	if err != nil {
		return err
	}
	var what contents
	if err := json.Unmarshal(res.Stdout, &what); err != nil {
		return fmt.Errorf("reading what the backup holds: %w", err)
	}
	for _, a := range what.Apps {
		if a.ID == app {
			return b.checkApp(ctx, r, snap, dir, a)
		}
	}
	return fmt.Errorf("the backup's description leaves out the App")
}

// checkApp checks an App's databases and secrets restored in dir, and
// restores each of its storage areas into a scratch volume.
func (b *Backup) checkApp(ctx context.Context, r repository, snap Snapshot, data string, a appContents) error {
	for _, name := range a.Postgres {
		if err := b.loadScratch(ctx, filepath.Join(data, "postgres", name+".dump")); err != nil {
			return fmt.Errorf("database %s: %w", name, err)
		}
	}
	for _, name := range a.Redis {
		f, err := os.Open(filepath.Join(data, "redis", name+".records"))
		if err != nil {
			return fmt.Errorf("Redis database %s: %w", name, err)
		}
		err = readRedisRecords(f, func(redisRecord) error { return nil })
		f.Close()
		if err != nil {
			return fmt.Errorf("Redis database %s: %w", name, err)
		}
	}
	saved, err := readSaved(data)
	if err != nil {
		return err
	}
	if err := b.secrets.Verify(a.ID, saved); err != nil {
		return err
	}
	for _, name := range a.Storage {
		if err := b.restoreScratchFiles(ctx, r, snap, a.ID, name); err != nil {
			return fmt.Errorf("storage %s: %w", name, err)
		}
	}
	return nil
}

// restoreScratchFiles restores one storage area into a scratch volume,
// which restic checks file by file, then removes it. The files keep their
// App's owners, which the Hub could not remove from its own staging area.
func (b *Backup) restoreScratchFiles(ctx context.Context, r repository, snap Snapshot, appID, name string) error {
	volume := b.cfg.Instance + "-backup-test-restore"
	if err := b.docker.createVolume(ctx, volume, nil); err != nil {
		return err
	}
	defer func() {
		if err := b.docker.removeVolume(context.WithoutCancel(ctx), volume); err != nil {
			b.log.Error("removing the test restore's scratch volume", "err", err)
		}
	}()
	res, err := b.resticOn(ctx, r, []volumeMount{{Volume: volume, Target: targetMount}},
		"restore", snap.ID+":"+root+"/apps/"+appID+"/files/"+name, "--target", targetMount, "--verify")
	if err == nil {
		err = res.err("restore")
	}
	return err
}

// checkHubState checks the Hub's restored state in dir: its database
// loads and the keys folder (the key that seals secrets) is there.
func (b *Backup) checkHubState(ctx context.Context, dir string) error {
	if err := b.loadScratch(ctx, filepath.Join(dir, "hub.dump")); err != nil {
		return fmt.Errorf("the Hub's database: %w", err)
	}
	keys, err := os.ReadDir(filepath.Join(dir, "keys"))
	if err != nil || len(keys) == 0 {
		return errors.New("the key that seals secrets did not come back")
	}
	return nil
}

// loadScratch loads a dump into the scratch database, then drops it.
func (b *Backup) loadScratch(ctx context.Context, dump string) error {
	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()
	db := pgx.Identifier{scratchDatabase}.Sanitize()
	drop := func() error {
		_, err := b.db.Exec(context.WithoutCancel(ctx), `DROP DATABASE IF EXISTS `+db+` WITH (FORCE)`)
		return err
	}
	if err := drop(); err != nil {
		return err
	}
	if _, err := b.db.Exec(ctx, `CREATE DATABASE `+db); err != nil {
		return err
	}
	err = b.docker.execIn(ctx, "postgres", b.pgEnv(),
		[]string{"pg_restore", "--username", b.pgUser(), "--dbname", scratchDatabase,
			"--no-owner", "--no-acl", "--exit-on-error", "--single-transaction"},
		f, nil)
	return errors.Join(err, drop())
}
