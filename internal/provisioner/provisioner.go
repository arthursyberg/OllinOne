// Package provisioner is the Data Provisioner: it creates each App's
// PostgreSQL databases and roles on the Hub's shared server and records
// which App Data belongs to which App.
//
// A database created during an install stays "pending" until the install
// keeps it (Keep). DropPending drops what is still pending, which is how a
// failed install, or a Hub stopped mid-install, removes only what it
// created. Kept databases are never dropped here: that is Purge's job.
package provisioner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Provisioner provisions App databases on the server db is connected to,
// as a role allowed to create roles and databases.
type Provisioner struct {
	db *pgxpool.Pool
	// host and port are where Apps reach the server, on their own network.
	host string
	port int
}

// New returns a Provisioner. Apps reach the server at host:port.
func New(db *pgxpool.Pool, host string, port int) *Provisioner {
	return &Provisioner{db: db, host: host, port: port}
}

// ErrUnsupported means the App needs something the Hub cannot provision yet.
var ErrUnsupported = errors.New("provisioner: unsupported need")

// Check reports an App's needs the Hub cannot provision yet, before
// anything is created.
func Check(needs apppackage.Needs) error {
	for _, d := range needs.Databases {
		if d.Engine != "postgres" {
			return fmt.Errorf("%w: %s databases are not available yet", ErrUnsupported, d.Engine)
		}
	}
	if len(needs.Storage) > 0 {
		return fmt.Errorf("%w: file storage is not available yet", ErrUnsupported)
	}
	return nil
}

// Provision creates (or, for kept App Data, reopens with a fresh password)
// every database the App needs and returns the environment variables that
// hand their connection details to the App's containers.
//
// For a database named "main" the App receives OLLINONE_POSTGRES_MAIN_URL
// (a postgres:// URL) and OLLINONE_POSTGRES_MAIN_HOST, _PORT, _DATABASE,
// _USER and _PASSWORD.
func (p *Provisioner) Provision(ctx context.Context, appID string, needs apppackage.Needs) ([]string, error) {
	if err := Check(needs); err != nil {
		return nil, err
	}
	var env []string
	for _, d := range needs.Databases {
		database, role := names(appID, d.Name)
		password, err := newPassword()
		if err != nil {
			return nil, err
		}
		if err := p.provisionPostgres(ctx, appID, d.Name, database, role, password); err != nil {
			return nil, fmt.Errorf("provisioner: database %s: %w", d.Name, err)
		}
		prefix := "OLLINONE_POSTGRES_" + envName(d.Name) + "_"
		u := url.URL{
			Scheme:   "postgres",
			User:     url.UserPassword(role, password),
			Host:     net.JoinHostPort(p.host, strconv.Itoa(p.port)),
			Path:     "/" + database,
			RawQuery: "sslmode=disable",
		}
		env = append(env,
			prefix+"URL="+u.String(),
			prefix+"HOST="+p.host,
			prefix+"PORT="+strconv.Itoa(p.port),
			prefix+"DATABASE="+database,
			prefix+"USER="+role,
			prefix+"PASSWORD="+password,
		)
	}
	return env, nil
}

func (p *Provisioner) provisionPostgres(ctx context.Context, appID, name, database, role, password string) error {
	var pending bool
	err := p.db.QueryRow(ctx, `SELECT pending FROM app_databases WHERE app_id = $1 AND name = $2`,
		appID, name).Scan(&pending)
	switch {
	case err == nil && !pending:
		// Kept App Data: the role's old password is gone with its old
		// containers, so give it a new one.
		_, err = p.db.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s PASSWORD %s`, ident(role), literal(password)))
		return err
	case err == nil:
		return fmt.Errorf("an unfinished install of this App still holds it")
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

// Keep marks the App's pending databases as App Data that outlives this
// install.
func (p *Provisioner) Keep(ctx context.Context, appID string) error {
	_, err := p.db.Exec(ctx, `UPDATE app_databases SET pending = false WHERE app_id = $1`, appID)
	return err
}

// DropPending drops the databases and roles an unfinished install of the
// App created, and forgets them. It is safe to repeat.
func (p *Provisioner) DropPending(ctx context.Context, appID string) error {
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
// its PostgreSQL databases: Redis and file storage, when they arrive, must
// be counted here too.
func (p *Provisioner) DataBytes(ctx context.Context, appID string) (int64, error) {
	var n int64
	err := p.db.QueryRow(ctx, `SELECT coalesce(sum(pg_database_size(database)), 0)::bigint
		FROM app_databases WHERE app_id = $1 AND NOT pending`, appID).Scan(&n)
	return n, err
}

// PendingApps lists Apps with databases an unfinished install left.
func (p *Provisioner) PendingApps(ctx context.Context) ([]string, error) {
	rows, err := p.db.Query(ctx, `SELECT DISTINCT app_id FROM app_databases WHERE pending`)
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

func newPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// literal quotes s as an SQL string literal. Only used for generated
// passwords (hex), which DDL statements cannot take as parameters.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
