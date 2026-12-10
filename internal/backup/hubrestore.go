package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moby/moby/client"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Whole-Hub restore: after a dead machine, an Admin installs a fresh Core
// and, in its first-run setup, restores the whole Hub from a Backup
// Destination with the backup key from their Recovery Kit. The fresh Core's
// setup has already set up its Tunnel, and that Tunnel, its token and
// domain, is the one the restored Hub runs on, not the backup's. A running Hub
// cannot swap its own state from under itself, so the restore runs in
// three steps across one restart of the Hub:
//
//  1. StartHubRestore, in the fresh Hub: opens the destination with the
//     typed key, picks the backup and saves the plan, with the Tunnel to
//     keep, beside the Hub's keys. The Hub then exits, and Docker starts it
//     again.
//  2. ResumeHubRestore, at that start, before anything opens the Hub's
//     database: puts the Hub's own state back. Its database (Users,
//     settings, installed Apps, secrets, the deleted-User list) is loaded
//     into a database of its own and only then put in place of the fresh
//     one; then the key that seals secrets and the backup key replace the
//     fresh Hub's. The Hub puts the kept Tunnel in place of the backup's
//     (HubRestore.Tunnel) before anything reads its domain, so the Hub,
//     its issuer and every App are at that domain's addresses.
//  3. FinishHubRestore, once the Hub's modules run on that state: makes
//     every App's databases and storage volumes again, restores its App
//     Data from the backup, recreates the containers of installed Apps
//     and starts them, and replays the deleted-User list to every App.
//
// See docs/adr/0011-a-whole-hub-restore-restarts-the-hub.md.

// Files of a whole-Hub restore. The plan and the typed key sit in the
// Hub's keys folder, which only the Hub and the backup runner read: the
// plan holds the destination's password or secret key and the tunnel
// token. They cannot be sealed: the key that seals secrets is replaced by
// the backup's halfway through.
const (
	planFile       = "restore-plan.json"
	restoreKeyFile = "restore.key"
	// statusFile is in the staging area, outside every step's scratch
	// folder.
	statusFile = "hub-restore.json"
	// hubRestoreDir is the staging folder the Hub's state is restored
	// into.
	hubRestoreDir = "hub-restore"
)

// Errors StartHubRestore returns before it changes anything.
var (
	// ErrNoHubBackup means the destination holds no backup of a Hub.
	ErrNoHubBackup = errors.New("backup: there is no backup of a Hub there")
	// ErrRestoring means a whole-Hub restore is already under way.
	ErrRestoring = errors.New("backup: the Hub is already being restored")
)

// HubRestoreState is how a whole-Hub restore stands.
type HubRestoreState string

const (
	HubRestoring     HubRestoreState = "restoring"
	HubRestored      HubRestoreState = "restored"
	HubRestoreFailed HubRestoreState = "failed"
)

// HubRestoreStatus is how the last whole-Hub restore went, for first-run
// setup to show.
type HubRestoreStatus struct {
	State HubRestoreState `json:"state"`
	// BackupTakenAt is when the backup being restored was taken.
	BackupTakenAt time.Time `json:"backupTakenAt"`
	// Error says why the restore failed, leaving the fresh Hub as it was.
	Error string `json:"error,omitempty"`
	// Problems name each App that a finished restore could not bring
	// back; each is an Alert too.
	Problems  []string  `json:"problems,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// hubRestorePlan is what StartHubRestore decided, for the Hub's next
// start.
type hubRestorePlan struct {
	// Destination is External or Bucket.
	Destination string              `json:"destination"`
	Settings    DestinationSettings `json:"settings"`
	Secret      string              `json:"secret,omitempty"`
	Snapshot    Snapshot            `json:"snapshot"`
	// Tunnel is the fresh Hub's Tunnel, which the restored Hub keeps.
	Tunnel tunnel.Settings `json:"tunnel"`
}

// HubRestore is a whole-Hub restore whose Hub state is back in place,
// waiting for FinishHubRestore.
type HubRestore struct{ plan hubRestorePlan }

// Tunnel is the Tunnel set up on the fresh Core before the restore, which
// the restored Hub runs on in place of the backup's: put it in place
// (tunnel.Service.Adopt) before anything reads the Tunnel's domain.
func (hr *HubRestore) Tunnel() tunnel.Settings { return hr.plan.Tunnel }

// HubRebuilder is App Lifecycle as a whole-Hub restore needs it.
type HubRebuilder interface {
	// InstalledApps lists the installed Apps by id.
	InstalledApps(ctx context.Context) ([]string, error)
	// Rebuild brings an App back on a fresh Core: it runs restore, which
	// puts back the App's App Data, then makes the containers of an
	// installed App and starts it; and it replays the deleted-User list
	// to the App.
	Rebuild(ctx context.Context, appID string, dataVersion apppackage.DataVersion, restore func(context.Context) error) error
}

// canonicalKey writes a backup key typed from a Recovery Kit exactly as
// the Hub that made it saved it: restic opens the repository only with
// those very characters.
func canonicalKey(typed string) (string, error) {
	n := NormalizeKey(typed)
	if len(n) != 40 || strings.Trim(n, "0123456789ABCDEFGHJKMNPQRSTVWXYZ") != "" {
		return "", ErrWrongKey
	}
	groups := make([]string, 0, 8)
	for i := 0; i < len(n); i += 5 {
		groups = append(groups, n[i:i+5])
	}
	return strings.Join(groups, "-"), nil
}

// destinationName is the name a destination of this kind has.
func destinationName(kind string) string {
	if kind == KindS3 {
		return Bucket
	}
	return External
}

// StartHubRestore readies a whole-Hub restore from the destination s
// (with its password or secret key), opened with the backup key typed from
// the Recovery Kit: the backup with id backupID, or the latest when it is
// empty. keep is the fresh Hub's Tunnel, which the restored Hub keeps in
// place of the backup's. Nothing changes yet: the Hub must restart, and
// the restore runs as it starts again (ResumeHubRestore). It is for a
// fresh Hub only, which the caller checks.
func (b *Backup) StartHubRestore(ctx context.Context, s DestinationSettings, secret, key, backupID string, keep tunnel.Settings) (Snapshot, error) {
	ctx = context.WithoutCancel(ctx)
	key, err := canonicalKey(key)
	if err != nil {
		return Snapshot{}, err
	}
	name := destinationName(strings.TrimSpace(s.Kind))
	if s, err = s.validate(name, b.cfg.HostFolders); err != nil {
		return Snapshot{}, err
	}
	if err := s.validSecret(secret); err != nil {
		return Snapshot{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.HubRestorePending() {
		return Snapshot{}, ErrRestoring
	}
	keyPath := filepath.Join(b.cfg.HubSecretsDir, restoreKeyFile)
	if err := writeFile(keyPath, func(f *os.File) error { _, err := f.WriteString(key); return err }); err != nil {
		return Snapshot{}, err
	}
	r := b.repositoryFor(name, s, secret)
	r.keyFile = restoreKeyFile
	snap, err := b.pickHubBackup(ctx, r, backupID)
	if err == nil {
		err = writeJSON(filepath.Join(b.cfg.HubSecretsDir, planFile),
			hubRestorePlan{Destination: name, Settings: s, Secret: secret, Snapshot: snap, Tunnel: keep})
	}
	if err != nil {
		os.Remove(keyPath)
		return Snapshot{}, r.redact(err)
	}
	b.writeHubRestoreStatus(HubRestoreStatus{State: HubRestoring, BackupTakenAt: snap.TakenAt})
	return snap, nil
}

// pickHubBackup opens r and finds the backup to restore: the one with id
// (or the only one it starts), or the latest.
func (b *Backup) pickHubBackup(ctx context.Context, r repository, id string) (Snapshot, error) {
	release, err := b.attach(ctx, r)
	if err != nil {
		return Snapshot{}, &DestinationTestError{Err: err}
	}
	defer release()
	probe, cancel := context.WithTimeout(ctx, b.cfg.ProbeTimeout)
	res, err := b.resticOn(probe, r, nil, "cat", "config")
	cancel()
	switch {
	case err != nil:
		return Snapshot{}, err
	case res.Stopped:
		return Snapshot{}, &DestinationTestError{Err: fmt.Errorf("backup: %s still refused the Hub after %s: %w",
			r.label, b.cfg.ProbeTimeout, res.err("cat config"))}
	case res.Code == resticNoRepository:
		return Snapshot{}, ErrNoHubBackup
	case res.Code == resticWrongKey:
		return Snapshot{}, ErrWrongKey
	case res.Code != 0:
		return Snapshot{}, &DestinationTestError{Err: fmt.Errorf("backup: could not reach %s: %w", r.label, res.err("cat config"))}
	}
	res, err = b.resticOn(ctx, r, nil, "snapshots", "--host", "ollinone", "--tag", tagAll, "--json")
	if err == nil {
		err = res.err("snapshots")
	}
	if err != nil {
		return Snapshot{}, err
	}
	snaps, err := parseSnapshots(res.Stdout)
	if err != nil {
		return Snapshot{}, err
	}
	if len(snaps) == 0 {
		return Snapshot{}, ErrNoHubBackup
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return snaps[0], nil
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

// HubRestorePending reports whether a whole-Hub restore is under way: the
// Hub is about to restart for it, or is finishing it.
func (b *Backup) HubRestorePending() bool {
	_, err := os.Stat(filepath.Join(b.cfg.HubSecretsDir, planFile))
	return err == nil
}

// HubRestoreStatus returns how the last whole-Hub restore went, or nil
// when there was none.
func (b *Backup) HubRestoreStatus() (*HubRestoreStatus, error) {
	return readHubRestoreStatus(b.cfg.StagingDir)
}

func readHubRestoreStatus(stagingDir string) (*HubRestoreStatus, error) {
	raw, err := os.ReadFile(filepath.Join(stagingDir, statusFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st HubRestoreStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("backup: reading how the Hub's restore went: %w", err)
	}
	return &st, nil
}

func (b *Backup) writeHubRestoreStatus(st HubRestoreStatus) {
	st.UpdatedAt = time.Now().UTC()
	if err := writeJSON(filepath.Join(b.cfg.StagingDir, statusFile), st); err != nil {
		b.log.Error("recording how the Hub's restore goes", "err", err)
	}
}

// ResumeHubRestore puts back the Hub's own state for a whole-Hub restore
// StartHubRestore readied, if there is one: its database, at databaseURL,
// the key that seals secrets and the backup key. Call it as the Hub
// starts, before anything opens its database or reads those keys, and
// pass what it returns to FinishHubRestore once the Hub's modules run.
//
// A failure before the fresh Hub's database is replaced ends the restore
// there, recorded for first-run setup to show, and the fresh Hub starts as
// it was. Only a failure after that is returned: the Hub must not start
// on half its state, and the next start tries again.
func ResumeHubRestore(ctx context.Context, cfg Config, databaseURL string, log *slog.Logger) (*HubRestore, error) {
	raw, err := os.ReadFile(filepath.Join(cfg.HubSecretsDir, planFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	b := &Backup{cfg: cfg, log: log}
	fail := func(err error) (*HubRestore, error) {
		log.Error("restoring the Hub failed; it starts as it was", "err", err)
		b.endHubRestore()
		b.writeHubRestoreStatus(HubRestoreStatus{State: HubRestoreFailed, Error: err.Error()})
		return nil, nil
	}
	if err != nil {
		return fail(err)
	}
	var plan hubRestorePlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return fail(fmt.Errorf("backup: reading the restore's plan: %w", err))
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("backup: docker: %w", err)
	}
	defer cli.Close()
	b.docker = &docker{cli: cli, instance: cfg.Instance}
	log.Info("restoring the Hub's state", "backup", plan.Snapshot.ID, "taken", plan.Snapshot.TakenAt)

	// The typed key is in place of the backup key once a start got that
	// far, and the restore carries on from the top.
	r := b.repositoryFor(plan.Destination, plan.Settings, plan.Secret)
	if _, err := os.Stat(filepath.Join(cfg.HubSecretsDir, restoreKeyFile)); err == nil {
		r.keyFile = restoreKeyFile
	}
	dir := filepath.Join(cfg.StagingDir, hubRestoreDir)
	if err := b.fetchHubState(ctx, r, plan.Snapshot, dir); err != nil {
		return fail(fmt.Errorf("backup: reading the Hub's state from the backup: %w", r.redact(err)))
	}
	keys, err := b.stageKeys(dir)
	if err != nil {
		return fail(err)
	}
	if err := b.loadHubDatabase(ctx, databaseURL, filepath.Join(dir, "hub.dump")); err != nil {
		var placed *replacedError
		if errors.As(err, &placed) {
			return nil, err
		}
		return fail(fmt.Errorf("backup: loading the Hub's database: %w", err))
	}
	// Renames, once the database is in place: the state and the keys
	// that open its secrets change together.
	for _, k := range keys {
		if err := os.Rename(k+".restoring", k); err != nil {
			return nil, fmt.Errorf("backup: putting the Hub's keys back: %w", err)
		}
	}
	if r.keyFile != "" {
		if err := os.Rename(filepath.Join(cfg.HubSecretsDir, restoreKeyFile), cfg.KeyFile); err != nil {
			return nil, fmt.Errorf("backup: putting the backup key back: %w", err)
		}
	}
	log.Info("the Hub's state is back; restoring Apps next")
	return &HubRestore{plan: plan}, nil
}

// fetchHubState restores the Hub's state (its database's dump and its
// keys folder) and the backup's description from snap into dir.
func (b *Backup) fetchHubState(ctx context.Context, r repository, snap Snapshot, dir string) error {
	if err := resetDir(dir); err != nil {
		return err
	}
	release, err := b.attach(ctx, r)
	if err != nil {
		return err
	}
	defer release()
	stagingVolume, err := b.docker.hubVolume(ctx, b.cfg.StagingDir)
	if err != nil {
		return err
	}
	res, err := b.resticOn(ctx, r, []volumeMount{{Volume: stagingVolume, Subpath: hubRestoreDir, Target: restoreMount}},
		"restore", snap.ID+":"+root+"/hub", "--target", restoreMount, "--verify")
	if err == nil {
		err = res.err("restore")
	}
	if err != nil {
		return err
	}
	res, err = b.resticOn(ctx, r, nil, "dump", snap.ID, root+"/backup.json")
	if err == nil {
		err = res.err("dump")
	}
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "backup.json"), func(f *os.File) error { _, err := f.Write(res.Stdout); return err })
}

// stageKeys copies each key the backup holds (the key that seals secrets)
// next to the Hub's own, as <name>.restoring, and returns the paths they
// go to.
func (b *Backup) stageKeys(dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "keys"))
	if err != nil {
		return nil, fmt.Errorf("backup: the backup holds no keys of the Hub: %w", err)
	}
	skip := []string{filepath.Base(b.cfg.KeyFile), planFile, restoreKeyFile}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || slices.Contains(skip, name) ||
			strings.HasSuffix(name, ".restoring") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "keys", name))
		if err != nil {
			return nil, err
		}
		to := filepath.Join(b.cfg.HubSecretsDir, name)
		if err := writeFile(to+".restoring", func(f *os.File) error {
			if _, err := f.Write(raw); err != nil {
				return err
			}
			return f.Sync()
		}); err != nil {
			return nil, err
		}
		out = append(out, to)
	}
	if len(out) == 0 {
		return nil, errors.New("backup: the backup holds no key that seals the Hub's secrets")
	}
	return out, nil
}

// replacedError is a failure after the Hub's database was dropped for the
// restored one.
type replacedError struct{ err error }

func (e *replacedError) Error() string { return e.err.Error() }
func (e *replacedError) Unwrap() error { return e.err }

// loadHubDatabase loads the dump into a database of its own and, only once
// that succeeded, puts it in place of the Hub's database. A failed load
// leaves the Hub's database as it was.
func (b *Backup) loadHubDatabase(ctx context.Context, databaseURL, dump string) error {
	if _, err := os.Stat(dump); err != nil {
		return fmt.Errorf("the backup holds no dump of it: %w", err)
	}
	cc, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return err
	}
	hubDB, user, password := cc.Database, cc.User, cc.Password
	// Not the Hub's database, which is dropped below.
	cc.Database = "postgres"
	conn, err := connectWaiting(ctx, cc, time.Minute)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	staging := restoringName(hubDB)
	tmp, db := pgx.Identifier{staging}.Sanitize(), pgx.Identifier{hubDB}.Sanitize()
	drop := func() error {
		_, err := conn.Exec(context.WithoutCancel(ctx), `DROP DATABASE IF EXISTS `+tmp+` WITH (FORCE)`)
		return err
	}
	if err := drop(); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, `CREATE DATABASE `+tmp); err != nil {
		return err
	}
	f, err := os.Open(dump)
	if err != nil {
		return errors.Join(err, drop())
	}
	defer f.Close()
	err = b.docker.execIn(ctx, "postgres", []string{"PGPASSWORD=" + password},
		[]string{"pg_restore", "--username", user, "--dbname", staging,
			"--no-owner", "--no-acl", "--exit-on-error", "--single-transaction"},
		f, nil)
	if err != nil {
		return errors.Join(err, drop())
	}
	if _, err := conn.Exec(ctx, `DROP DATABASE IF EXISTS `+db+` WITH (FORCE)`); err != nil {
		return errors.Join(err, drop())
	}
	if _, err := conn.Exec(ctx, `ALTER DATABASE `+tmp+` RENAME TO `+db); err != nil {
		return &replacedError{fmt.Errorf("backup: putting the restored database in place: %w", err)}
	}
	return nil
}

// connectWaiting connects with cc, waiting up to wait for PostgreSQL to
// accept connections.
func connectWaiting(ctx context.Context, cc *pgx.ConnConfig, wait time.Duration) (*pgx.Conn, error) {
	deadline := time.Now().Add(wait)
	for {
		conn, err := pgx.ConnectConfig(ctx, cc)
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("backup: the database server is not reachable: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// FinishHubRestore brings back every App of a Hub whose state
// ResumeHubRestore put back: it makes the Apps' databases and storage
// volumes again, restores each App's App Data (installed or Uninstalled)
// from the backup, and has apps rebuild and start each installed App and
// replay the deleted-User list to it. An App that cannot be brought back
// does not stop the others: it is an Alert, and named in the restore's
// status.
func (b *Backup) FinishHubRestore(ctx context.Context, hr *HubRestore, apps HubRebuilder) {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	plan := hr.plan
	r := b.repositoryFor(plan.Destination, plan.Settings, plan.Secret)
	problems := map[string]error{}

	var what contents
	raw, err := os.ReadFile(filepath.Join(b.cfg.StagingDir, hubRestoreDir, "backup.json"))
	if err == nil {
		err = json.Unmarshal(raw, &what)
	}
	if err != nil {
		problems["hub"] = fmt.Errorf("reading what the backup holds: %w", err)
	}
	if err := b.data.Recreate(ctx); err != nil {
		problems["hub"] = errors.Join(problems["hub"], fmt.Errorf("making Apps' databases and storage again: %w", err))
	}
	restored := map[string]bool{}
	release, err := b.attach(ctx, r)
	if err != nil {
		problems["hub"] = errors.Join(problems["hub"], err)
	} else {
		for _, a := range what.Apps {
			restored[a.ID] = true
			b.log.Info("restoring an App", "app", a.ID)
			if err := b.restoreFrom(ctx, r, plan.Snapshot, a.ID, apps.Rebuild); err != nil {
				problems[a.ID] = err
			}
		}
		release()
	}
	// Installed Apps without App Data come back too.
	installed, err := apps.InstalledApps(ctx)
	if err != nil {
		problems["hub"] = errors.Join(problems["hub"], err)
	}
	for _, id := range installed {
		if restored[id] {
			continue
		}
		b.log.Info("restoring an App", "app", id)
		if err := apps.Rebuild(ctx, id, 0, func(context.Context) error { return nil }); err != nil {
			problems[id] = err
		}
	}

	st := HubRestoreStatus{State: HubRestored, BackupTakenAt: plan.Snapshot.TakenAt}
	for id, err := range problems {
		if err == nil {
			continue
		}
		msg := r.redact(err).Error()
		b.log.Error("restoring the Hub left a problem", "app", id, "err", msg)
		st.Problems = append(st.Problems, id+": "+msg)
		if b.alerts != nil {
			if err := b.alerts.Raise(ctx, alerts.RestoreFailed, id,
				"Restoring the Hub from its backup could not bring this back: "+msg); err != nil {
				b.log.Error("raising a restore Alert", "err", err)
			}
		}
	}
	slices.Sort(st.Problems)
	b.endHubRestore()
	b.writeHubRestoreStatus(st)
	b.log.Info("the Hub is restored", "problems", len(st.Problems))
}

// endHubRestore removes the restore's plan, the key typed for it and what
// it staged.
func (b *Backup) endHubRestore() {
	for _, p := range []string{
		filepath.Join(b.cfg.HubSecretsDir, planFile),
		filepath.Join(b.cfg.HubSecretsDir, restoreKeyFile),
		filepath.Join(b.cfg.StagingDir, hubRestoreDir),
	} {
		if err := os.RemoveAll(p); err != nil {
			b.log.Error("cleaning up after the Hub's restore", "path", p, "err", err)
		}
	}
}
