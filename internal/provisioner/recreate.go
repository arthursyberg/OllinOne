package provisioner

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Recreate makes again the kept App Data the Hub's records name but the
// servers lack, as on a fresh Core whose Hub state was just restored: each
// PostgreSQL role (closed, as kept App Data is until its App is opened)
// with its empty database, and each storage area's volume, under this
// Hub's own volume names. Redis databases need nothing here: Valkey's
// numbered databases always exist, and Provision sets up an App's Redis
// user when its App Data is opened. What exists is left as it is, so it
// can run again.
func (p *Provisioner) Recreate(ctx context.Context) error {
	var errs []error
	rows, err := p.db.Query(ctx, `SELECT database, role FROM app_databases WHERE NOT pending ORDER BY database`)
	if err != nil {
		return err
	}
	type pg struct{ database, role string }
	dbs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pg, error) {
		var x pg
		return x, r.Scan(&x.database, &x.role)
	})
	if err != nil {
		return err
	}
	for _, x := range dbs {
		if err := p.recreatePostgres(ctx, x.database, x.role); err != nil {
			errs = append(errs, fmt.Errorf("provisioner: database %s: %w", x.database, err))
		}
	}

	if p.cfg.Volumes == nil {
		return errors.Join(errs...)
	}
	rows, err = p.db.Query(ctx, `SELECT app_id, name, volume FROM app_storage WHERE NOT pending ORDER BY app_id, name`)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	type area struct{ appID, name, volume string }
	areas, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (area, error) {
		var x area
		return x, r.Scan(&x.appID, &x.name, &x.volume)
	})
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, x := range areas {
		// Another Core may name its volumes after another platform.
		volume := p.cfg.Volumes.VolumeName(x.appID, x.name)
		if volume != x.volume {
			if _, err := p.db.Exec(ctx, `UPDATE app_storage SET volume = $3 WHERE app_id = $1 AND name = $2`,
				x.appID, x.name, volume); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if err := p.cfg.Volumes.CreateVolume(ctx, volume, x.appID); err != nil {
			errs = append(errs, fmt.Errorf("provisioner: storage %s of %s: %w", x.name, x.appID, err))
		}
	}
	return errors.Join(errs...)
}

func (p *Provisioner) recreatePostgres(ctx context.Context, database, role string) error {
	var roleExists, dbExists bool
	if err := p.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1),
		EXISTS (SELECT 1 FROM pg_database WHERE datname = $2)`, role, database).Scan(&roleExists, &dbExists); err != nil {
		return err
	}
	if !roleExists {
		if _, err := p.db.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s NOLOGIN`, ident(role))); err != nil {
			return err
		}
	}
	if dbExists {
		return nil
	}
	for _, stmt := range []string{
		fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, ident(database), ident(role)),
		fmt.Sprintf(`REVOKE ALL ON DATABASE %s FROM PUBLIC`, ident(database)),
	} {
		if _, err := p.db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
