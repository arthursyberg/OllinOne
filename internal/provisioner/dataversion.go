package provisioner

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// The data version of App Data: which shape of data it holds, numbered by
// the App Packages' dataVersion. The Hub never runs an App version with a
// lower dataVersion on App Data of a higher one, because that version
// cannot read it.

// DataTooNewError means the App's App Data was written by a version with
// a higher data version than the one that would run on it.
type DataTooNewError struct {
	// Kept is the App Data's data version; Wanted, that of the version
	// that would run on it.
	Kept, Wanted apppackage.DataVersion
}

func (e *DataTooNewError) Error() string {
	return fmt.Sprintf("provisioner: the App's data has data version %d, written by a newer version; this version has data version %d and cannot read it",
		e.Kept, e.Wanted)
}

// DataVersion returns the data version of the App's App Data, or 0 when
// the Hub has none recorded: the App has no App Data, or was installed
// before the Hub kept track.
func (p *Provisioner) DataVersion(ctx context.Context, appID string) (apppackage.DataVersion, error) {
	var v apppackage.DataVersion
	err := p.db.QueryRow(ctx, `SELECT data_version FROM app_data_versions WHERE app_id = $1`, appID).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return v, err
}

// CheckDataVersion returns a *DataTooNewError when an App version with
// data version v may not run on the App's App Data.
func (p *Provisioner) CheckDataVersion(ctx context.Context, appID string, v apppackage.DataVersion) error {
	kept, err := p.DataVersion(ctx, appID)
	if err != nil {
		return err
	}
	if kept > v {
		return &DataTooNewError{Kept: kept, Wanted: v}
	}
	return nil
}

// RaiseDataVersion records that an App version with data version v ran on
// the App's App Data, which may have moved it to that shape. A lower v
// changes nothing.
func (p *Provisioner) RaiseDataVersion(ctx context.Context, appID string, v apppackage.DataVersion) error {
	if v < 1 {
		return nil
	}
	_, err := p.db.Exec(ctx, `INSERT INTO app_data_versions (app_id, data_version) VALUES ($1, $2)
		ON CONFLICT (app_id) DO UPDATE SET data_version = greatest(app_data_versions.data_version, excluded.data_version)`,
		appID, v)
	return err
}

// SetDataVersion records the data version of App Data a restore put back,
// which may be lower than before. 0 (a backup that did not record it)
// changes nothing.
func (p *Provisioner) SetDataVersion(ctx context.Context, appID string, v apppackage.DataVersion) error {
	if v < 1 {
		return nil
	}
	_, err := p.db.Exec(ctx, `INSERT INTO app_data_versions (app_id, data_version) VALUES ($1, $2)
		ON CONFLICT (app_id) DO UPDATE SET data_version = excluded.data_version`, appID, v)
	return err
}

// forgetDataVersion forgets the data version of App Data that is gone.
func (p *Provisioner) forgetDataVersion(ctx context.Context, appID string) error {
	_, err := p.db.Exec(ctx, `DELETE FROM app_data_versions WHERE app_id = $1`, appID)
	return err
}
