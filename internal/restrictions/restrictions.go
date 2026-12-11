// Package restrictions decides which Users may open which Apps.
//
// By default every User may open every App. An Admin may put a
// Restriction on an App, naming the Users who may open it; everyone else
// is restricted out: the Hub leaves the App off their home screen and the
// OIDC Provider refuses to sign them in to it.
//
// A Restriction belongs to the App's id, not to one installation, so it
// stays with the App's App Data when the App is Uninstalled and holds
// again if it is installed again; Purging the App Data removes it. A
// deleted User drops out of every Restriction.
package restrictions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Restriction is who may open an App.
type Restriction struct {
	// Restricted is whether only Users is allowed. When false every User
	// may open the App and Users is empty.
	Restricted bool
	// Users are the usernames of the Users who may open the App, sorted.
	Users []string
}

// UnknownUsersError is returned by Set when it names Users the Hub does
// not have.
type UnknownUsersError struct{ Usernames []string }

func (e *UnknownUsersError) Error() string {
	return "no such User: " + strings.Join(e.Usernames, ", ")
}

// Restrictions are every App's Restriction, kept in the Hub's own database.
type Restrictions struct{ db *pgxpool.Pool }

// New returns the Restrictions kept in db.
func New(db *pgxpool.Pool) *Restrictions { return &Restrictions{db: db} }

// Get returns appID's Restriction. An App without one is open to every
// User.
func (a *Restrictions) Get(ctx context.Context, appID string) (Restriction, error) {
	var restricted bool
	if err := a.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app_restrictions WHERE app_id = $1)`,
		appID).Scan(&restricted); err != nil {
		return Restriction{}, fmt.Errorf("restrictions: %w", err)
	}
	if !restricted {
		return Restriction{Users: []string{}}, nil
	}
	rows, err := a.db.Query(ctx, `SELECT u.username FROM app_restriction_users r
		JOIN users u ON u.id = r.user_id WHERE r.app_id = $1 ORDER BY u.username`, appID)
	if err != nil {
		return Restriction{}, fmt.Errorf("restrictions: %w", err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return Restriction{}, fmt.Errorf("restrictions: %w", err)
	}
	return Restriction{Restricted: true, Users: users}, nil
}

// Set replaces appID's Restriction with r and returns it as stored. With
// r.Restricted false the App is open to every User again. Naming a User
// the Hub does not have changes nothing and returns *UnknownUsersError.
func (a *Restrictions) Set(ctx context.Context, appID string, r Restriction) (Restriction, error) {
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM app_restrictions WHERE app_id = $1`, appID); err != nil {
			return err
		}
		if !r.Restricted {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO app_restrictions (app_id) VALUES ($1)`, appID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT username FROM users WHERE username = ANY($1)`, r.Users)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		var unknown []string
		for _, u := range r.Users {
			if !slices.Contains(found, u) && !slices.Contains(unknown, u) {
				unknown = append(unknown, u)
			}
		}
		if len(unknown) > 0 {
			return &UnknownUsersError{Usernames: unknown}
		}
		_, err = tx.Exec(ctx, `INSERT INTO app_restriction_users (app_id, user_id)
			SELECT $1, id FROM users WHERE username = ANY($2)`, appID, r.Users)
		return err
	})
	var unknown *UnknownUsersError
	if errors.As(err, &unknown) {
		return Restriction{}, err
	}
	if err != nil {
		return Restriction{}, fmt.Errorf("restrictions: %w", err)
	}
	return a.Get(ctx, appID)
}

// Allowed says whether the User userID may open appID. It asks through db:
// the transaction the caller holds, or else the pool. Asking the pool while
// holding a transaction takes a second connection, and when everyone holding
// one waits for another, none is ever free.
func (a *Restrictions) Allowed(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, appID string, userID int64) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM app_restrictions WHERE app_id = $1)
		OR EXISTS (SELECT 1 FROM app_restriction_users WHERE app_id = $1 AND user_id = $2)`,
		appID, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("restrictions: %w", err)
	}
	return ok, nil
}

// RestrictedOut returns the ids of the Apps the User userID is
// restricted out of: those to leave off their home screen.
func (a *Restrictions) RestrictedOut(ctx context.Context, userID int64) (map[string]bool, error) {
	rows, err := a.db.Query(ctx, `SELECT r.app_id FROM app_restrictions r
		WHERE NOT EXISTS (SELECT 1 FROM app_restriction_users u WHERE u.app_id = r.app_id AND u.user_id = $1)`,
		userID)
	if err != nil {
		return nil, fmt.Errorf("restrictions: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("restrictions: %w", err)
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
