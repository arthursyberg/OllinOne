// Package backup is the Hub's Backup module: every night it takes one
// encrypted restic snapshot of everything the Hub holds, to the Hub's own
// disk, and it restores a single App to a chosen backup.
//
// A snapshot holds, as one point in time:
//
//   - every App's kept App Data, installed or Uninstalled: PostgreSQL
//     databases as logical dumps, Redis databases as DUMP records, file
//     storage as files, and the App's secrets (still sealed);
//   - the Hub's state: a dump of its own database (Users, settings,
//     installed Apps, secrets, the certificate authority) and the key that
//     seals secrets.
//
// Databases are dumped first, into a staging area, and the snapshot of
// staging area and file storage is taken after, in one restic run, so a
// restore gets databases, files and secrets that belong together.
//
// restic runs in a short-lived container (see docker.go). Every snapshot
// is encrypted with the backup key from the Recovery Kit. Retention keeps
// 7 daily, 4 weekly and 12 monthly snapshots. Failures and a missed night
// are Alerts.
package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/client"
	"github.com/redis/go-redis/v9"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/secrets"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Config is where the Backup module finds what it backs up and keeps.
type Config struct {
	// Instance is the platform's Docker Compose project name.
	Instance string
	// KeyFile holds the backup key; it is made on first start.
	KeyFile string
	// HubSecretsDir is the folder (a volume of its own) holding the key
	// that seals secrets, and KeyFile. It goes into every snapshot, less
	// the backup key.
	HubSecretsDir string
	// StagingDir is a volume of the Hub's where dumps are written before
	// the snapshot and read back during a restore.
	StagingDir string
	// At is the time of day of the nightly backup, as "HH:MM" in the
	// Hub's local time.
	At string
	// MaxAge is how long the Hub may go without a successful backup
	// before it raises an Alert.
	MaxAge time.Duration
}

// Repository names the restic repository on the Hub's own disk.
const Repository = "hub-disk"

// Kinds of backup, kept as snapshot tags.
const (
	Nightly  = "nightly"
	OnDemand = "on-demand"
	// PreUpdate is a backup of one App taken just before it is updated:
	// rolling the update back restores it.
	PreUpdate = "pre-update"
)

// Snapshot tags. A backup of everything carries tagAll, and retention
// applies to those. A pre-update backup carries tagPreUpdate instead, so
// retention never prunes it: the Hub keeps the last one of each App.
const (
	tagAll       = "ollinone"
	tagPreUpdate = "ollinone-update"
)

// Snapshot paths: everything is under root, the staging area's snapshot
// folder.
const (
	root         = "/ollinone"
	keysMount    = "/keys"
	repoMount    = "/repo"
	restoreMount = "/restore"
	targetMount  = "/target"
)

// Retention: restic forget's policy.
var retention = []string{"--keep-daily", "7", "--keep-weekly", "4", "--keep-monthly", "12"}

// AppRestorer is App Lifecycle as a restore needs it: it takes the App
// down while restore runs, then starts it again with its App Data as
// restored.
type AppRestorer interface {
	RestoreData(ctx context.Context, appID string, dataVersion apppackage.DataVersion, restore func(context.Context) error) error
}

// RestoreFunc takes an App down while restore puts back its App Data at
// data version dataVersion (0 if the backup did not record it), then
// brings it up again. AppRestorer.RestoreData is one.
type RestoreFunc func(ctx context.Context, appID string, dataVersion apppackage.DataVersion, restore func(context.Context) error) error

// Backup is the Backup module.
type Backup struct {
	cfg     Config
	db      *pgxpool.Pool
	data    *provisioner.Provisioner
	secrets *secrets.Store
	valkey  *redis.Client
	apps    AppRestorer
	alerts  *alerts.Alerts
	docker  *docker
	key     string
	log     *slog.Logger
	at      clock

	// mu serialises every job on the repository: restic's forget and
	// check need it to themselves, and the staging area is shared.
	mu sync.Mutex
}

// New returns the Backup module, creating the backup key on first start.
// valkey may be nil when the Hub has no Redis.
func New(cfg Config, db *pgxpool.Pool, data *provisioner.Provisioner, sec *secrets.Store, valkey *redis.Client,
	apps AppRestorer, al *alerts.Alerts, log *slog.Logger) (*Backup, error) {
	at, err := parseClock(cfg.At)
	if err != nil {
		return nil, err
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = 24 * time.Hour
	}
	key, err := LoadOrCreateKey(cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("backup: docker: %w", err)
	}
	return &Backup{cfg: cfg, db: db, data: data, secrets: sec, valkey: valkey, apps: apps, alerts: al,
		docker: &docker{cli: cli, instance: cfg.Instance}, key: key, log: log, at: at}, nil
}

// Close releases the Docker client.
func (b *Backup) Close() error { return b.docker.cli.Close() }

// Snapshot is one backup.
type Snapshot struct {
	ID      string
	TakenAt time.Time
	// Kind is Nightly or OnDemand.
	Kind string
	// Apps lists the Apps whose App Data it holds, by id.
	Apps []string
}

// contents describes what a snapshot holds; it is saved in it as
// backup.json.
type contents struct {
	TakenAt time.Time     `json:"takenAt"`
	Apps    []appContents `json:"apps"`
}

type appContents struct {
	ID string `json:"id"`
	// DataVersion is the shape of the App Data, 0 if unknown.
	DataVersion apppackage.DataVersion `json:"dataVersion,omitempty"`
	Postgres    []string               `json:"postgres"`
	Redis       []string               `json:"redis"`
	Storage     []string               `json:"storage"`
}

// ensureStatus records that the Hub backs up to the repository from now
// on, unless it already does.
func (b *Backup) ensureStatus(ctx context.Context) error {
	_, err := b.db.Exec(ctx, `INSERT INTO backup_status (repository) VALUES ($1) ON CONFLICT DO NOTHING`, Repository)
	return err
}

// Take takes a backup of everything now, applies retention and returns
// the new snapshot. Its outcome raises or clears the "backup failed"
// Alert. It carries on even if ctx is cancelled once it starts.
func (b *Backup) Take(ctx context.Context, kind string) (Snapshot, error) {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureStatus(ctx); err != nil {
		return Snapshot{}, err
	}
	snap, err := b.take(ctx, kind, "")
	b.record(ctx, snap.ID != "", err)
	return snap, err
}

// TakeBeforeUpdate backs up one App's App Data now, as a PreUpdate
// backup. Retention leaves PreUpdate backups alone (see
// ForgetBeforeUpdate), and a failure is no Alert: the update it was for
// does not go ahead.
func (b *Backup) TakeBeforeUpdate(ctx context.Context, appID string) (Snapshot, error) {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.take(ctx, PreUpdate, appID)
}

// record keeps the outcome of a backup and raises or clears its Alerts.
// taken says a snapshot was saved, even if a later step (retention) then
// failed: that still counts as a backup, but the failure is an Alert.
func (b *Backup) record(ctx context.Context, taken bool, failure error) {
	var err error
	if taken {
		_, err = b.db.Exec(ctx, `UPDATE backup_status SET last_success_at = now() WHERE repository = $1`, Repository)
		err = errors.Join(err, b.alerts.Clear(ctx, alerts.BackupOverdue, Repository))
	}
	if failure == nil {
		err = errors.Join(err, b.alerts.Clear(ctx, alerts.BackupFailed, Repository))
	} else {
		b.log.Error("backup failed", "repository", Repository, "err", failure)
		_, ferr := b.db.Exec(ctx, `UPDATE backup_status SET last_failure_at = now(), last_error = $2 WHERE repository = $1`,
			Repository, failure.Error())
		err = errors.Join(err, ferr, b.alerts.Raise(ctx, alerts.BackupFailed, Repository,
			"The last backup to the Hub's disk failed: "+failure.Error()))
	}
	if err != nil {
		b.log.Error("recording a backup's outcome", "err", err)
	}
}

// take takes a backup of everything, or a PreUpdate backup of one App
// when appID is set.
func (b *Backup) take(ctx context.Context, kind, appID string) (Snapshot, error) {
	if err := b.openRepository(ctx); err != nil {
		return Snapshot{}, err
	}
	stage := filepath.Join(b.cfg.StagingDir, "snapshot")
	defer os.RemoveAll(stage)
	if err := resetDir(stage); err != nil {
		return Snapshot{}, err
	}
	what, mounts, err := b.stage(ctx, stage, appID)
	if err != nil {
		return Snapshot{}, err
	}
	if appID != "" && len(what.Apps) == 0 {
		return Snapshot{}, ErrNoAppData
	}
	stagingVolume, err := b.docker.hubVolume(ctx, b.cfg.StagingDir)
	if err != nil {
		return Snapshot{}, err
	}
	secretsVolume, err := b.docker.hubVolume(ctx, b.cfg.HubSecretsDir)
	if err != nil {
		return Snapshot{}, err
	}
	mounts = append([]volumeMount{
		{Volume: stagingVolume, Subpath: "snapshot", Target: root, ReadOnly: true},
		{Volume: secretsVolume, Target: root + "/hub/keys", ReadOnly: true},
	}, mounts...)

	tag := tagAll
	if appID != "" {
		tag = tagPreUpdate
	}
	args := []string{"backup", root, "--host", "ollinone", "--tag", tag, "--tag", kind,
		"--exclude", root + "/hub/keys/" + filepath.Base(b.cfg.KeyFile), "--json"}
	for _, a := range what.Apps {
		args = append(args, "--tag", "app="+a.ID)
	}
	if _, err := b.restic(ctx, mounts, "unlock"); err != nil {
		return Snapshot{}, err
	}
	res, err := b.restic(ctx, mounts, args...)
	if err != nil {
		return Snapshot{}, err
	}
	if err := res.err("backup"); err != nil {
		return Snapshot{}, err
	}
	id := snapshotID(res.Stdout)
	if id == "" {
		return Snapshot{}, errors.New("backup: restic named no snapshot")
	}
	snap := Snapshot{ID: id, TakenAt: what.TakenAt, Kind: kind}
	for _, a := range what.Apps {
		snap.Apps = append(snap.Apps, a.ID)
	}
	if appID != "" {
		return snap, nil
	}
	forget := append([]string{"forget", "--host", "ollinone", "--tag", tagAll, "--group-by", "host", "--prune"}, retention...)
	res, err = b.restic(ctx, nil, forget...)
	if err == nil {
		err = res.err("forget")
	}
	if err != nil {
		return snap, fmt.Errorf("backup: the backup was taken, but pruning old backups failed: %w", err)
	}
	return snap, nil
}

// ForgetBeforeUpdate removes the App's PreUpdate backups but keep, the
// one its last update can be rolled back to (none when keep is empty).
// Until then a failed update leaves its backup behind, so the rollback
// point of an earlier update never goes missing.
func (b *Backup) ForgetBeforeUpdate(ctx context.Context, appID, keep string) error {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	res, err := b.restic(ctx, nil, "snapshots", "--host", "ollinone", "--tag", tagPreUpdate+",app="+appID, "--json")
	if err != nil {
		return err
	}
	if err := res.err("snapshots"); err != nil {
		return err
	}
	snaps, err := parseSnapshots(res.Stdout)
	if err != nil {
		return err
	}
	args := []string{"forget", "--prune"}
	for _, s := range snaps {
		if s.ID != keep {
			args = append(args, s.ID)
		}
	}
	if len(args) == 2 {
		return nil
	}
	res, err = b.restic(ctx, nil, args...)
	if err != nil {
		return err
	}
	return res.err("forget")
}

// openRepository makes the repository on first use.
func (b *Backup) openRepository(ctx context.Context) error {
	if err := b.docker.ensureVolume(ctx, b.repositoryVolume()); err != nil {
		return fmt.Errorf("backup: creating the repository's volume: %w", err)
	}
	res, err := b.restic(ctx, nil, "cat", "config")
	if err != nil {
		return err
	}
	if res.Code != resticNoRepository {
		return res.err("opening the repository")
	}
	res, err = b.restic(ctx, nil, "init")
	if err != nil {
		return err
	}
	return res.err("init")
}

func (b *Backup) repositoryVolume() string { return b.cfg.Instance + "-backups" }

// restic runs a restic command on the repository, with the backup key and
// the given extra mounts.
func (b *Backup) restic(ctx context.Context, mounts []volumeMount, args ...string) (resticResult, error) {
	secretsVolume, err := b.docker.hubVolume(ctx, b.cfg.HubSecretsDir)
	if err != nil {
		return resticResult{}, err
	}
	all := append([]volumeMount{
		{Volume: b.repositoryVolume(), Target: repoMount},
		{Volume: secretsVolume, Target: keysMount, ReadOnly: true},
	}, mounts...)
	env := []string{
		"RESTIC_REPOSITORY=" + repoMount,
		"RESTIC_PASSWORD_FILE=" + keysMount + "/" + filepath.Base(b.cfg.KeyFile),
	}
	return b.docker.runRestic(ctx, env, all, append([]string{"--no-cache"}, args...)...)
}

// stage writes the dumps of every database and the description of the
// snapshot into dir, makes a mount point in it for each storage area and
// returns those mounts. When appID is set, it stages that App's App Data
// alone, and none of the Hub's state.
func (b *Backup) stage(ctx context.Context, dir, appID string) (contents, []volumeMount, error) {
	what := contents{TakenAt: time.Now().UTC()}
	if err := os.MkdirAll(filepath.Join(dir, "hub", "keys"), 0o700); err != nil {
		return what, nil, err
	}
	if appID == "" {
		if err := b.dumpPostgres(ctx, b.db.Config().ConnConfig.Database, filepath.Join(dir, "hub", "hub.dump")); err != nil {
			return what, nil, fmt.Errorf("backup: the Hub's database: %w", err)
		}
	}
	inventory, err := b.data.Inventory(ctx)
	if err != nil {
		return what, nil, err
	}
	var mounts []volumeMount
	for _, a := range inventory {
		if appID != "" && a.AppID != appID {
			continue
		}
		app := appContents{ID: a.AppID, DataVersion: a.DataVersion, Postgres: []string{}, Redis: []string{}, Storage: []string{}}
		data := filepath.Join(dir, "apps", a.AppID, "data")
		for _, sub := range []string{"postgres", "redis"} {
			if err := os.MkdirAll(filepath.Join(data, sub), 0o700); err != nil {
				return what, nil, err
			}
		}
		for _, pg := range a.Postgres {
			if err := b.dumpPostgres(ctx, pg.Database, filepath.Join(data, "postgres", pg.Name+".dump")); err != nil {
				return what, nil, fmt.Errorf("backup: %s database %s: %w", a.AppID, pg.Name, err)
			}
			app.Postgres = append(app.Postgres, pg.Name)
		}
		for _, rd := range a.Redis {
			if b.valkey == nil {
				return what, nil, fmt.Errorf("backup: %s has a Redis database, but the Hub has no Redis", a.AppID)
			}
			err := writeFile(filepath.Join(data, "redis", rd.Name+".records"), func(f *os.File) error {
				return dumpRedis(ctx, b.valkey, rd.Index, f)
			})
			if err != nil {
				return what, nil, fmt.Errorf("backup: %s Redis database %s: %w", a.AppID, rd.Name, err)
			}
			app.Redis = append(app.Redis, rd.Name)
		}
		kept, err := b.secrets.Kept(ctx, a.AppID)
		if err != nil {
			return what, nil, err
		}
		if err := writeJSON(filepath.Join(data, "secrets.json"), kept); err != nil {
			return what, nil, err
		}
		if err := writeJSON(filepath.Join(data, "data.json"), dataInfo{DataVersion: a.DataVersion}); err != nil {
			return what, nil, err
		}
		for _, st := range a.Storage {
			if err := os.MkdirAll(filepath.Join(dir, "apps", a.AppID, "files", st.Name), 0o700); err != nil {
				return what, nil, err
			}
			mounts = append(mounts, volumeMount{Volume: st.Volume,
				Target: root + "/apps/" + a.AppID + "/files/" + st.Name, ReadOnly: true})
			app.Storage = append(app.Storage, st.Name)
		}
		what.Apps = append(what.Apps, app)
	}
	return what, mounts, writeJSON(filepath.Join(dir, "backup.json"), what)
}

// dumpPostgres writes a logical dump (pg_dump's custom format) of the
// database to path. pg_dump runs in the PostgreSQL container, so its
// version always matches the server's.
func (b *Backup) dumpPostgres(ctx context.Context, database, path string) error {
	return writeFile(path, func(f *os.File) error {
		return b.docker.execIn(ctx, "postgres", b.pgEnv(),
			[]string{"pg_dump", "--username", b.pgUser(), "--dbname", database, "--format", "custom", "--no-owner", "--no-acl"},
			nil, f)
	})
}

func (b *Backup) pgUser() string { return b.db.Config().ConnConfig.User }
func (b *Backup) pgEnv() []string {
	return []string{"PGPASSWORD=" + b.db.Config().ConnConfig.Password}
}

// snapshotID finds the new snapshot's id in restic backup's JSON output.
func snapshotID(out []byte) string {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var m struct {
			MessageType string `json:"message_type"`
			SnapshotID  string `json:"snapshot_id"`
		}
		if json.Unmarshal(line, &m) == nil && m.MessageType == "summary" {
			return m.SnapshotID
		}
	}
	return ""
}

// List returns the backups in the repository, newest first.
func (b *Backup) List(ctx context.Context) ([]Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.list(ctx)
}

func (b *Backup) list(ctx context.Context) ([]Snapshot, error) {
	if err := b.docker.ensureVolume(ctx, b.repositoryVolume()); err != nil {
		return nil, err
	}
	res, err := b.restic(ctx, nil, "snapshots", "--host", "ollinone", "--tag", tagAll, "--tag", tagPreUpdate, "--json")
	if err != nil {
		return nil, err
	}
	if res.Code == resticNoRepository {
		return []Snapshot{}, nil
	}
	if err := res.err("snapshots"); err != nil {
		return nil, err
	}
	return parseSnapshots(res.Stdout)
}

func parseSnapshots(out []byte) ([]Snapshot, error) {
	var raw []struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"`
		Tags []string  `json:"tags"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("backup: reading restic's list of snapshots: %w", err)
	}
	snaps := make([]Snapshot, 0, len(raw))
	for _, r := range raw {
		s := Snapshot{ID: r.ID, TakenAt: r.Time.UTC(), Apps: []string{}}
		for _, t := range r.Tags {
			switch {
			case t == Nightly || t == OnDemand || t == PreUpdate:
				s.Kind = t
			case strings.HasPrefix(t, "app="):
				s.Apps = append(s.Apps, strings.TrimPrefix(t, "app="))
			}
		}
		sort.Strings(s.Apps)
		snaps = append(snaps, s)
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].TakenAt.After(snaps[j].TakenAt) })
	return snaps, nil
}

// dataInfo is what a snapshot records about an App's App Data besides the
// data itself, as data.json next to it.
type dataInfo struct {
	DataVersion apppackage.DataVersion `json:"dataVersion,omitempty"`
}

// Status is how backing up has gone.
type Status struct {
	LastSuccessAt *time.Time
	LastFailureAt *time.Time
	// LastError is why the last failure failed.
	LastError string
}

// Status returns how backing up to the Hub's disk has gone.
func (b *Backup) Status(ctx context.Context) (Status, error) {
	var s Status
	var lastErr *string
	err := b.db.QueryRow(ctx, `SELECT last_success_at, last_failure_at, last_error FROM backup_status WHERE repository = $1`,
		Repository).Scan(&s.LastSuccessAt, &s.LastFailureAt, &lastErr)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	if lastErr != nil {
		s.LastError = *lastErr
	}
	return s, nil
}

func resetDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

// writeFile writes path whole through write, removing it on failure.
func writeFile(path string, write func(*os.File) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = write(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func writeJSON(path string, v any) error {
	return writeFile(path, func(f *os.File) error { return json.NewEncoder(f).Encode(v) })
}
