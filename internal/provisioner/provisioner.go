// Package provisioner is the Data Provisioner: it creates each App's
// PostgreSQL databases and roles, Redis databases with their ACL users,
// file-storage areas and generated secrets, and records which App Data
// belongs to which App.
//
// Everything created during an install stays "pending" until the install
// keeps it (Keep). DropPending removes what is still pending, which is how
// a failed install, or a Hub stopped mid-install, removes only what it
// created. Kept App Data is never removed here: that is Purge's job.
package provisioner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/arthursyberg/OllinOne/internal/secrets"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Config is where the Data Provisioner makes App Data.
type Config struct {
	// Postgres is the Hub's own database on the shared PostgreSQL server,
	// as a role allowed to create roles and databases. The Provisioner
	// records App Data there too.
	Postgres *pgxpool.Pool
	// PostgresHost and PostgresPort are where Apps reach that server, on
	// their own network.
	PostgresHost string
	PostgresPort int

	// Valkey is the shared Valkey server behind Apps' Redis databases,
	// signed in as a user allowed to manage ACL users. Nil means the Hub
	// has none, and Apps that need Redis are refused.
	Valkey *redis.Client
	// RedisHost and RedisPort are where Apps reach Valkey on their own
	// network.
	RedisHost string
	RedisPort int

	// Volumes holds Apps' file-storage areas. Nil means the Hub has no
	// file storage, and Apps that need it are refused.
	Volumes Volumes

	// Secrets keeps every password and key the Provisioner generates.
	Secrets *secrets.Store
}

// Volumes creates and removes the volumes that hold file-storage areas.
type Volumes interface {
	// CreateVolume creates the volume called name, or does nothing if it
	// exists.
	CreateVolume(ctx context.Context, name, appID string) error
	// VolumeExists reports whether the volume called name exists.
	VolumeExists(ctx context.Context, name string) (bool, error)
	// RemoveVolume removes the volume called name, if it exists.
	RemoveVolume(ctx context.Context, name string) error
	// VolumeName is the name of the volume holding one of an App's
	// storage areas.
	VolumeName(appID, storage string) string
}

// Provisioner provisions App Data.
type Provisioner struct {
	cfg Config
	db  *pgxpool.Pool
}

// New returns a Provisioner.
func New(cfg Config) *Provisioner {
	return &Provisioner{cfg: cfg, db: cfg.Postgres}
}

// ErrUnsupported means the App needs something the Hub cannot provision.
var ErrUnsupported = errors.New("provisioner: unsupported need")

// errUnfinished means an unfinished install of the App holds this App
// Data; it is dropped when the Hub next starts.
var errUnfinished = errors.New("an unfinished install of this App still holds it")

// ErrFull means every Redis database Valkey has is already given out.
var ErrFull = errors.New("provisioner: every Redis database is in use")

// Check reports an App's needs the Hub cannot provision, before anything
// is created.
func (p *Provisioner) Check(needs apppackage.Needs) error {
	for _, d := range needs.Databases {
		switch {
		case d.Engine == "redis" && p.cfg.Valkey == nil:
			return fmt.Errorf("%w: this Hub has no Redis server", ErrUnsupported)
		case d.Engine != "postgres" && d.Engine != "redis":
			return fmt.Errorf("%w: %s databases are not available", ErrUnsupported, d.Engine)
		}
	}
	if len(needs.Storage) > 0 && p.cfg.Volumes == nil {
		return fmt.Errorf("%w: this Hub has no file storage", ErrUnsupported)
	}
	return nil
}

// Provisioned is what an App's containers receive from its App Data.
type Provisioned struct {
	// Env holds the environment variables that hand the App its
	// connection details and secrets.
	Env []string
	// Volumes maps each of the App's storage areas to the volume that
	// holds it.
	Volumes map[string]string
}

// Provision creates (or, for kept App Data, reopens) everything the App
// needs and returns what its containers receive:
//
//   - for a PostgreSQL database named "main", OLLINONE_POSTGRES_MAIN_URL
//     (a postgres:// URL) and OLLINONE_POSTGRES_MAIN_HOST, _PORT,
//     _DATABASE, _USER and _PASSWORD;
//   - for a Redis database named "cache", OLLINONE_REDIS_CACHE_URL (a
//     redis:// URL that selects the App's database) and
//     OLLINONE_REDIS_CACHE_HOST, _PORT, _DATABASE (its number), _USER and
//     _PASSWORD;
//   - for a secret named "cookie-key", OLLINONE_SECRET_COOKIE_KEY;
//   - for each storage area, the volume to mount.
//
// Passwords and secrets come from the Secrets module, so a reinstalled
// App gets the same ones.
func (p *Provisioner) Provision(ctx context.Context, appID string, needs apppackage.Needs) (Provisioned, error) {
	out := Provisioned{Volumes: map[string]string{}}
	if err := p.Check(needs); err != nil {
		return out, err
	}
	for _, d := range needs.Databases {
		password, err := p.cfg.Secrets.Ensure(ctx, appID, d.Engine+":"+d.Name)
		if err != nil {
			return out, err
		}
		var env []string
		switch d.Engine {
		case "postgres":
			env, err = p.provisionPostgres(ctx, appID, d.Name, password)
		case "redis":
			env, err = p.provisionRedis(ctx, appID, d.Name, password)
		}
		if err != nil {
			return out, fmt.Errorf("provisioner: database %s: %w", d.Name, err)
		}
		out.Env = append(out.Env, env...)
	}
	for _, s := range needs.Secrets {
		value, err := p.cfg.Secrets.Ensure(ctx, appID, "secret:"+s.Name)
		if err != nil {
			return out, err
		}
		out.Env = append(out.Env, "OLLINONE_SECRET_"+envName(s.Name)+"="+value)
	}
	for _, s := range needs.Storage {
		volume, err := p.provisionStorage(ctx, appID, s.Name)
		if err != nil {
			return out, fmt.Errorf("provisioner: storage %s: %w", s.Name, err)
		}
		out.Volumes[s.Name] = volume
	}
	return out, nil
}

// connectionEnv lists a database's connection details as environment
// variables named prefix+URL, HOST, PORT, DATABASE, USER and PASSWORD.
func connectionEnv(prefix string, u url.URL, database, user, password string) []string {
	return []string{
		prefix + "URL=" + u.String(),
		prefix + "HOST=" + u.Hostname(),
		prefix + "PORT=" + u.Port(),
		prefix + "DATABASE=" + database,
		prefix + "USER=" + user,
		prefix + "PASSWORD=" + password,
	}
}

func (p *Provisioner) provisionPostgres(ctx context.Context, appID, name, password string) ([]string, error) {
	database, role := names(appID, name)
	if err := p.createPostgres(ctx, appID, name, database, role, password); err != nil {
		return nil, err
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(role, password),
		Host:     net.JoinHostPort(p.cfg.PostgresHost, strconv.Itoa(p.cfg.PostgresPort)),
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	return connectionEnv("OLLINONE_POSTGRES_"+envName(name)+"_", u, database, role, password), nil
}

func (p *Provisioner) createPostgres(ctx context.Context, appID, name, database, role, password string) error {
	var pending bool
	err := p.db.QueryRow(ctx, `SELECT pending FROM app_databases WHERE app_id = $1 AND name = $2`,
		appID, name).Scan(&pending)
	switch {
	case err == nil && !pending:
		// Kept App Data: set the password the Secrets module holds, which
		// is the role's own unless it was made before passwords were kept.
		_, err = p.db.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s PASSWORD %s`, ident(role), literal(password)))
		return err
	case err == nil:
		return errUnfinished
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	// Record it first, so a failure halfway still leaves a pending row for
	// DropPending to find.
	if _, err := p.db.Exec(ctx, `INSERT INTO app_databases (app_id, name, engine, database, role, pending)
		VALUES ($1, $2, 'postgres', $3, $4, true)`, appID, name, database, role); err != nil {
		return err
	}
	for _, stmt := range []string{
		fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD %s`, ident(role), literal(password)),
		// CREATE DATABASE cannot run in a transaction, so each statement
		// runs on its own.
		fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, ident(database), ident(role)),
		fmt.Sprintf(`REVOKE ALL ON DATABASE %s FROM PUBLIC`, ident(database)),
	} {
		if _, err := p.db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provisioner) provisionRedis(ctx context.Context, appID, name, password string) ([]string, error) {
	_, user := names(appID, name)
	index, err := p.createRedis(ctx, appID, name, user, password)
	if err != nil {
		return nil, err
	}
	u := url.URL{
		Scheme: "redis",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(p.cfg.RedisHost, strconv.Itoa(p.cfg.RedisPort)),
		Path:   "/" + strconv.Itoa(index),
	}
	return connectionEnv("OLLINONE_REDIS_"+envName(name)+"_", u, strconv.Itoa(index), user, password), nil
}

// createRedis gives the App a Redis database of its own (or finds the one
// it kept) and sets up its ACL user, which may use that database and no
// other. It returns the database's number.
func (p *Provisioner) createRedis(ctx context.Context, appID, name, user, password string) (int, error) {
	var index int
	var pending bool
	err := p.db.QueryRow(ctx, `SELECT db_index, pending FROM app_redis_databases WHERE app_id = $1 AND name = $2`,
		appID, name).Scan(&index, &pending)
	switch {
	case err == nil && pending:
		return 0, errUnfinished
	case errors.Is(err, pgx.ErrNoRows):
		// Record it first, so a failure halfway still leaves a pending
		// row for DropPending to find. The lowest free number is taken;
		// installs run one at a time.
		err = p.db.QueryRow(ctx, `INSERT INTO app_redis_databases (app_id, name, db_index, acl_user, pending)
			SELECT $1, $2, min(i), $3, true FROM generate_series(1, 1023) AS i
			WHERE i NOT IN (SELECT db_index FROM app_redis_databases)
			RETURNING db_index`, appID, name, user).Scan(&index)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23502" { // min() of nothing is NULL
			return 0, ErrFull
		}
		if err != nil {
			return 0, err
		}
		// A database that was given out before is emptied when it is
		// freed; empty it again in case Valkey kept something anyway.
		if err := p.flushRedis(ctx, index); err != nil {
			return 0, err
		}
	case err != nil:
		return 0, err
	}
	// Set afresh for kept App Data too, which also turns the user back on.
	if err := p.cfg.Valkey.Do(ctx, append([]any{"ACL", "SETUSER", user, "reset", "on", ">" + password,
		"resetdbs", fmt.Sprintf("db=%d", index)}, appACL...)...).Err(); err != nil {
		return 0, err
	}
	return index, p.saveACL(ctx)
}

// appACL is what every App's Valkey user may do, besides using its own
// database: every key in it, but no channel (Pub/Sub is shared by every
// database), nothing Redis counts as dangerous (FLUSHALL, MOVE, SWAPDB,
// KEYS, CONFIG...) except FLUSHDB, and nothing that touches the function
// libraries or script cache, which every database shares: one App could
// otherwise flush or call another's. EVAL and EVALSHA stay allowed; a
// script runs with its caller's rights.
var appACL = []any{"~*", "resetchannels", "+@all", "-@dangerous", "+flushdb",
	"-function", "-fcall", "-fcall_ro", "-script|flush"}

// saveACL writes Valkey's ACL file after a change, so its users survive a
// Valkey restart.
func (p *Provisioner) saveACL(ctx context.Context) error {
	return p.cfg.Valkey.Do(ctx, "ACL", "SAVE").Err()
}

func (p *Provisioner) flushRedis(ctx context.Context, index int) error {
	conn := p.cfg.Valkey.Conn()
	defer conn.Close()
	if err := conn.Select(ctx, index).Err(); err != nil {
		return err
	}
	return conn.FlushDB(ctx).Err()
}

// provisionStorage creates the volume for one of the App's storage areas
// (or finds the one it kept) and returns its name.
func (p *Provisioner) provisionStorage(ctx context.Context, appID, name string) (string, error) {
	var volume string
	var pending bool
	err := p.db.QueryRow(ctx, `SELECT volume, pending FROM app_storage WHERE app_id = $1 AND name = $2`,
		appID, name).Scan(&volume, &pending)
	switch {
	case err == nil && pending:
		return "", errUnfinished
	case err == nil:
		// Kept App Data. A volume that has gone missing is not quietly
		// made again: the App would start without its files.
		exists, err := p.cfg.Volumes.VolumeExists(ctx, volume)
		if err == nil && !exists {
			err = fmt.Errorf("its kept volume %s is missing", volume)
		}
		return volume, err
	case !errors.Is(err, pgx.ErrNoRows):
		return "", err
	}
	volume = p.cfg.Volumes.VolumeName(appID, name)
	if _, err := p.db.Exec(ctx, `INSERT INTO app_storage (app_id, name, volume, pending)
		VALUES ($1, $2, $3, true)`, appID, name, volume); err != nil {
		return "", err
	}
	return volume, p.cfg.Volumes.CreateVolume(ctx, volume, appID)
}

// Keep marks the App's pending App Data as kept: it outlives this install.
func (p *Provisioner) Keep(ctx context.Context, appID string) error {
	for _, table := range []string{"app_databases", "app_redis_databases", "app_storage"} {
		if _, err := p.db.Exec(ctx, `UPDATE `+table+` SET pending = false WHERE app_id = $1`, appID); err != nil {
			return err
		}
	}
	return p.cfg.Secrets.Keep(ctx, appID)
}

// DropPending removes the App Data an unfinished install of the App
// created, and forgets it. It is safe to repeat.
func (p *Provisioner) DropPending(ctx context.Context, appID string) error {
	errs := []error{p.dropPendingPostgres(ctx, appID)}
	if p.cfg.Valkey != nil {
		errs = append(errs, p.dropPendingRedis(ctx, appID))
	}
	if p.cfg.Volumes != nil {
		errs = append(errs, p.dropPendingStorage(ctx, appID))
	}
	errs = append(errs, p.cfg.Secrets.DropPending(ctx, appID))
	return errors.Join(errs...)
}

func (p *Provisioner) dropPendingPostgres(ctx context.Context, appID string) error {
	rows, err := p.db.Query(ctx, `SELECT database, role FROM app_databases WHERE app_id = $1 AND pending`, appID)
	if err != nil {
		return err
	}
	type pair struct{ database, role string }
	pairs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pair, error) {
		var x pair
		return x, r.Scan(&x.database, &x.role)
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range pairs {
		_, err := p.db.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, ident(x.database)))
		if err == nil {
			_, err = p.db.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, ident(x.role)))
		}
		if err == nil {
			_, err = p.db.Exec(ctx, `DELETE FROM app_databases WHERE database = $1 AND pending`, x.database)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: dropping %s: %w", x.database, err))
		}
	}
	return errors.Join(errs...)
}

// DataBytes returns the disk the App's kept App Data takes. Today that is
// its PostgreSQL databases; its Redis databases and file storage are not
// counted yet.
func (p *Provisioner) DataBytes(ctx context.Context, appID string) (int64, error) {
	var n int64
	err := p.db.QueryRow(ctx, `SELECT coalesce(sum(pg_database_size(database)), 0)::bigint
		FROM app_databases WHERE app_id = $1 AND NOT pending`, appID).Scan(&n)
	return n, err
}

func (p *Provisioner) dropPendingRedis(ctx context.Context, appID string) error {
	rows, err := p.db.Query(ctx, `SELECT db_index, acl_user FROM app_redis_databases WHERE app_id = $1 AND pending`, appID)
	if err != nil {
		return err
	}
	type db struct {
		index int
		user  string
	}
	dbs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (db, error) {
		var x db
		return x, r.Scan(&x.index, &x.user)
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range dbs {
		// Deleting the user also disconnects it.
		err := p.cfg.Valkey.Do(ctx, "ACL", "DELUSER", x.user).Err()
		if err == nil {
			err = p.saveACL(ctx)
		}
		if err == nil {
			err = p.flushRedis(ctx, x.index)
		}
		if err == nil {
			_, err = p.db.Exec(ctx, `DELETE FROM app_redis_databases WHERE acl_user = $1 AND pending`, x.user)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: dropping Redis database %d: %w", x.index, err))
		}
	}
	return errors.Join(errs...)
}

func (p *Provisioner) dropPendingStorage(ctx context.Context, appID string) error {
	rows, err := p.db.Query(ctx, `SELECT volume FROM app_storage WHERE app_id = $1 AND pending`, appID)
	if err != nil {
		return err
	}
	volumes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var errs []error
	for _, v := range volumes {
		err := p.cfg.Volumes.RemoveVolume(ctx, v)
		if err == nil {
			_, err = p.db.Exec(ctx, `DELETE FROM app_storage WHERE volume = $1 AND pending`, v)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: removing volume %s: %w", v, err))
		}
	}
	return errors.Join(errs...)
}

// PendingApps lists Apps with App Data an unfinished install left.
func (p *Provisioner) PendingApps(ctx context.Context) ([]string, error) {
	rows, err := p.db.Query(ctx, `SELECT app_id FROM app_databases WHERE pending
		UNION SELECT app_id FROM app_redis_databases WHERE pending
		UNION SELECT app_id FROM app_storage WHERE pending
		UNION SELECT app_id FROM app_secrets WHERE pending`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// maxIdent is PostgreSQL's identifier length limit.
const maxIdent = 63

// names derives the database and role name of an App's database. Both are
// the same: app_<app id>_<name>_<hash>, readable but made unique by a hash
// of the exact id and name (org.a-b and org.a.b would otherwise meet), and
// shortened to fit PostgreSQL's limit.
func names(appID, name string) (database, role string) {
	sum := sha256.Sum256([]byte(appID + "\x00" + name))
	suffix := "_" + hex.EncodeToString(sum[:5])
	n := "app_" + strings.NewReplacer(".", "_", "-", "_").Replace(appID+"_"+name)
	if len(n) > maxIdent-len(suffix) {
		n = n[:maxIdent-len(suffix)]
	}
	return n + suffix, n + suffix
}

func envName(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// literal quotes s as an SQL string literal. Only used for generated
// passwords (hex), which DDL statements cannot take as parameters.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
