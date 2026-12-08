package provisioner

import (
	"context"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Kept App Data as the Backup module sees it: where each App's databases
// and files are (Inventory), and how an App's credentials are put back in
// step with restored secrets (Reopen).

// AppData is where an App's kept App Data lives.
type AppData struct {
	AppID    string
	Postgres []PostgresDB
	Redis    []RedisDB
	Storage  []StorageArea
	// DataVersion is the shape of the data, or 0 when the Hub has none
	// recorded.
	DataVersion apppackage.DataVersion
}

// PostgresDB is one of an App's PostgreSQL databases.
type PostgresDB struct {
	// Name is the App Package's name for it.
	Name     string
	Database string
	Role     string
}

// RedisDB is one of an App's Redis databases on the shared Valkey server.
type RedisDB struct {
	Name  string
	Index int
}

// StorageArea is one of an App's file-storage areas.
type StorageArea struct {
	Name   string
	Volume string
}

// Inventory lists the kept App Data of every App that has any, installed
// or not, by App id. Pending App Data, which an unfinished install holds,
// is left out.
func (p *Provisioner) Inventory(ctx context.Context) ([]AppData, error) {
	ids, err := p.KeptApps(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]*AppData{}
	for _, id := range ids {
		byID[id] = &AppData{AppID: id}
	}
	get := func(id string) *AppData {
		if byID[id] == nil {
			byID[id] = &AppData{AppID: id}
		}
		return byID[id]
	}

	rows, err := p.db.Query(ctx, `SELECT app_id, name, database, role FROM app_databases WHERE NOT pending ORDER BY app_id, name`)
	if err != nil {
		return nil, err
	}
	var appID string
	var pg PostgresDB
	if _, err := pgx.ForEachRow(rows, []any{&appID, &pg.Name, &pg.Database, &pg.Role}, func() error {
		a := get(appID)
		a.Postgres = append(a.Postgres, pg)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = p.db.Query(ctx, `SELECT app_id, name, db_index FROM app_redis_databases WHERE NOT pending ORDER BY app_id, name`)
	if err != nil {
		return nil, err
	}
	var rd RedisDB
	if _, err := pgx.ForEachRow(rows, []any{&appID, &rd.Name, &rd.Index}, func() error {
		a := get(appID)
		a.Redis = append(a.Redis, rd)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = p.db.Query(ctx, `SELECT app_id, name, volume FROM app_storage WHERE NOT pending ORDER BY app_id, name`)
	if err != nil {
		return nil, err
	}
	var st StorageArea
	if _, err := pgx.ForEachRow(rows, []any{&appID, &st.Name, &st.Volume}, func() error {
		a := get(appID)
		a.Storage = append(a.Storage, st)
		return nil
	}); err != nil {
		return nil, err
	}

	out := make([]AppData, 0, len(byID))
	for _, a := range byID {
		if a.DataVersion, err = p.DataVersion(ctx, a.AppID); err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppID < out[j].AppID })
	return out, nil
}

// Reopen provisions the App's kept App Data again, as at install, and
// returns the environment variables its containers receive from it. After
// a restore has put back older secrets, this sets the App's database
// passwords to match them and hands the App the restored ones.
func (p *Provisioner) Reopen(ctx context.Context, appID string) ([]string, error) {
	var needs apppackage.Needs
	rows, err := p.db.Query(ctx, `SELECT name, 'postgres' FROM app_databases WHERE app_id = $1 AND NOT pending
		UNION ALL SELECT name, 'redis' FROM app_redis_databases WHERE app_id = $1 AND NOT pending
		ORDER BY 2, 1`, appID)
	if err != nil {
		return nil, err
	}
	var name, engine string
	if _, err := pgx.ForEachRow(rows, []any{&name, &engine}, func() error {
		needs.Databases = append(needs.Databases, apppackage.Database{Name: name, Engine: engine})
		return nil
	}); err != nil {
		return nil, err
	}
	rows, err = p.db.Query(ctx, `SELECT name FROM app_secrets WHERE app_id = $1 AND NOT pending AND name LIKE 'secret:%' ORDER BY name`, appID)
	if err != nil {
		return nil, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&name}, func() error {
		needs.Secrets = append(needs.Secrets, apppackage.Secret{Name: strings.TrimPrefix(name, "secret:")})
		return nil
	}); err != nil {
		return nil, err
	}
	// Storage areas are only found again, never changed: their volumes
	// are mounted as they were.
	got, err := p.Provision(ctx, appID, needs)
	if err != nil {
		return nil, err
	}
	return got.Env, nil
}
