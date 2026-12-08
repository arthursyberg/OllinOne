package lifecycle

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/sources"
)

// FollowPromotions switches every App installed from the Community Source
// that the Official Source now lists over to the Official Source. Only the
// App's record changes: it keeps running the version it runs, with its
// App Data untouched (App Data follows the App's id, not its Source), and
// from then on it is offered only the versions the Official Source lists.
// It returns the ids of the Apps it switched.
func (l *Lifecycle) FollowPromotions(ctx context.Context) ([]string, error) {
	listings, err := l.shop.List(ctx)
	if err != nil {
		return nil, err
	}
	var official []string
	for _, ls := range listings {
		if ls.Source == sources.Official {
			official = append(official, ls.Manifest.ID)
		}
	}
	if len(official) == 0 {
		return nil, nil
	}
	rows, err := l.db.Query(ctx, `UPDATE apps SET source = $1
		WHERE source = $2 AND id = ANY($3) RETURNING id`, sources.Official, sources.Community, official)
	if err != nil {
		return nil, err
	}
	switched, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, id := range switched {
		l.log.Info("App promoted to the Official Source", "app", id)
	}
	return switched, nil
}
