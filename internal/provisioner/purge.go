package provisioner

import (
	"context"
	"errors"
	"fmt"

	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Kept App Data after Uninstall: what stops it being reached while no App
// uses it (Release), what it weighs (DataBytes, KeptApps), and the two
// ways App Data is destroyed: DropPending, for what an unfinished install
// made, and Purge, for everything an App kept. Nothing else in the Hub
// removes App Data.

// DropPending removes the App Data an unfinished install of the App
// created, and forgets it. Kept App Data is left alone. It is safe to
// repeat.
func (p *Provisioner) DropPending(ctx context.Context, appID string) error {
	errs := p.drop(ctx, appID, true)
	return errors.Join(append(errs, p.cfg.Secrets.DropPending(ctx, appID))...)
}

// Purge permanently destroys all of the App's App Data: its PostgreSQL
// databases and roles, its Redis databases and users, its file-storage
// volumes and its secrets. It is safe to repeat. The caller makes sure
// the App is not installed.
func (p *Provisioner) Purge(ctx context.Context, appID string) error {
	errs := p.drop(ctx, appID, false)
	if len(errs) > 0 {
		// Keep the secrets while anything they open is left, so a retried
		// Purge, or a reinstall, still finds them.
		return errors.Join(errs...)
	}
	return p.cfg.Secrets.Purge(ctx, appID)
}

// drop removes the App's databases and storage areas, only the pending
// ones when pendingOnly is set.
func (p *Provisioner) drop(ctx context.Context, appID string, pendingOnly bool) []error {
	errs := []error{p.dropPostgres(ctx, appID, pendingOnly)}
	if p.cfg.Valkey != nil {
		errs = append(errs, p.dropRedis(ctx, appID, pendingOnly))
	}
	if p.cfg.Volumes != nil {
		errs = append(errs, p.dropStorage(ctx, appID, pendingOnly))
	}
	var out []error
	for _, err := range errs {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}

// which is the SQL that picks the App's rows: all of them, or only the
// pending ones.
func which(pendingOnly bool) string {
	if pendingOnly {
		return `app_id = $1 AND pending`
	}
	return `app_id = $1`
}

func (p *Provisioner) dropPostgres(ctx context.Context, appID string, pendingOnly bool) error {
	rows, err := p.db.Query(ctx, `SELECT database, role FROM app_databases WHERE `+which(pendingOnly), appID)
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
			_, err = p.db.Exec(ctx, `DELETE FROM app_databases WHERE database = $1`, x.database)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: dropping %s: %w", x.database, err))
		}
	}
	return errors.Join(errs...)
}

func (p *Provisioner) dropRedis(ctx context.Context, appID string, pendingOnly bool) error {
	rows, err := p.db.Query(ctx, `SELECT db_index, acl_user FROM app_redis_databases WHERE `+which(pendingOnly), appID)
	if err != nil {
		return err
	}
	dbs, err := pgx.CollectRows(rows, scanRedis)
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
			_, err = p.db.Exec(ctx, `DELETE FROM app_redis_databases WHERE acl_user = $1`, x.user)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: dropping Redis database %d: %w", x.index, err))
		}
	}
	return errors.Join(errs...)
}

type redisDB struct {
	index int
	user  string
}

func scanRedis(r pgx.CollectableRow) (redisDB, error) {
	var x redisDB
	return x, r.Scan(&x.index, &x.user)
}

func (p *Provisioner) dropStorage(ctx context.Context, appID string, pendingOnly bool) error {
	rows, err := p.db.Query(ctx, `SELECT volume FROM app_storage WHERE `+which(pendingOnly), appID)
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
			_, err = p.db.Exec(ctx, `DELETE FROM app_storage WHERE volume = $1`, v)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: removing volume %s: %w", v, err))
		}
	}
	return errors.Join(errs...)
}

// Release shuts the App's kept databases while the App is not installed:
// its PostgreSQL roles may no longer sign in and its Valkey users are
// turned off, and any connection they still hold is closed. Nothing is
// deleted, and Provision opens them again when the same App is
// installed. It is safe to repeat.
func (p *Provisioner) Release(ctx context.Context, appID string) error {
	var errs []error
	rows, err := p.db.Query(ctx, `SELECT role FROM app_databases WHERE app_id = $1`, appID)
	if err != nil {
		return err
	}
	roles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, role := range roles {
		_, err := p.db.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s NOLOGIN`, ident(role)))
		if err == nil {
			_, err = p.db.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1`, role)
		}
		if err != nil && !isUndefinedObject(err) {
			errs = append(errs, fmt.Errorf("provisioner: closing role %s: %w", role, err))
		}
	}
	if p.cfg.Valkey == nil {
		return errors.Join(errs...)
	}
	rows, err = p.db.Query(ctx, `SELECT db_index, acl_user FROM app_redis_databases WHERE app_id = $1`, appID)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	dbs, err := pgx.CollectRows(rows, scanRedis)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, x := range dbs {
		err := p.cfg.Valkey.Do(ctx, "ACL", "SETUSER", x.user, "off").Err()
		if err == nil {
			err = p.cfg.Valkey.Do(ctx, "CLIENT", "KILL", "USER", x.user).Err()
			if isNoSuchClient(err) {
				err = nil
			}
		}
		if err == nil {
			err = p.saveACL(ctx)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("provisioner: closing Redis user %s: %w", x.user, err))
		}
	}
	return errors.Join(errs...)
}

// DataBytes returns the disk the App's kept App Data takes: its
// PostgreSQL databases, the memory its Redis databases use and its file
// storage. Secrets are too small to count.
func (p *Provisioner) DataBytes(ctx context.Context, appID string) (int64, error) {
	var n int64
	err := p.db.QueryRow(ctx, `SELECT coalesce(sum(pg_database_size(database)), 0)::bigint
		FROM app_databases WHERE app_id = $1 AND NOT pending`, appID).Scan(&n)
	if err != nil {
		return 0, err
	}
	if p.cfg.Valkey != nil {
		rows, err := p.db.Query(ctx, `SELECT db_index, acl_user FROM app_redis_databases WHERE app_id = $1 AND NOT pending`, appID)
		if err != nil {
			return 0, err
		}
		dbs, err := pgx.CollectRows(rows, scanRedis)
		if err != nil {
			return 0, err
		}
		for _, x := range dbs {
			b, err := p.redisBytes(ctx, x.index)
			if err != nil {
				return 0, fmt.Errorf("provisioner: sizing Redis database %d: %w", x.index, err)
			}
			n += b
		}
	}
	if p.cfg.Volumes != nil {
		rows, err := p.db.Query(ctx, `SELECT volume FROM app_storage WHERE app_id = $1 AND NOT pending`, appID)
		if err != nil {
			return 0, err
		}
		volumes, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return 0, err
		}
		if len(volumes) > 0 {
			sizes, err := p.cfg.Volumes.VolumeSizes(ctx)
			if err != nil {
				return 0, fmt.Errorf("provisioner: sizing file storage: %w", err)
			}
			for _, v := range volumes {
				n += sizes[v]
			}
		}
	}
	return n, nil
}

// redisSample is how many keys of a Redis database redisBytes weighs; a
// bigger database is estimated from them.
const redisSample = 10000

// redisBytes returns the memory a Redis database's keys use.
func (p *Provisioner) redisBytes(ctx context.Context, index int) (int64, error) {
	conn := p.cfg.Valkey.Conn()
	defer conn.Close()
	if err := conn.Select(ctx, index).Err(); err != nil {
		return 0, err
	}
	total, err := conn.DBSize(ctx).Result()
	if err != nil || total == 0 {
		return 0, err
	}
	var bytes, weighed int64
	var cursor uint64
	for weighed < redisSample {
		keys, next, err := conn.Scan(ctx, cursor, "", 1000).Result()
		if err != nil {
			return 0, err
		}
		for _, k := range keys {
			b, err := conn.MemoryUsage(ctx, k).Result()
			if err != nil {
				continue // the key went meanwhile
			}
			bytes += b
			weighed++
		}
		if cursor = next; cursor == 0 {
			break
		}
	}
	if weighed == 0 {
		return 0, nil
	}
	return bytes * max(total, weighed) / weighed, nil
}

// KeptApps lists the Apps with kept App Data, installed or not.
func (p *Provisioner) KeptApps(ctx context.Context) ([]string, error) {
	rows, err := p.db.Query(ctx, `SELECT app_id FROM app_databases WHERE NOT pending
		UNION SELECT app_id FROM app_redis_databases WHERE NOT pending
		UNION SELECT app_id FROM app_storage WHERE NOT pending
		UNION SELECT app_id FROM app_secrets WHERE NOT pending
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// isUndefinedObject reports a PostgreSQL error about a role that is not
// there, which Release takes as already closed.
func isUndefinedObject(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42704"
}

// isNoSuchClient reports Valkey answering CLIENT KILL with no connection
// to close.
func isNoSuchClient(err error) bool {
	return err != nil && strings.Contains(err.Error(), "No such client")
}
