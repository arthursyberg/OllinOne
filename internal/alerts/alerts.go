// Package alerts is the single list of Hub problems shown to Admins:
// a backup that failed, an App that is unhealthy, an update that was rolled
// back. Modules that notice problems are Sources; the list gathers them, and
// an Admin dismisses an Alert once they have dealt with it.
package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Alert is one problem on the Hub.
type Alert struct {
	// ID names the Alert across reads, so a dismissal sticks.
	ID string
	// Kind says what sort of problem it is, for clients to branch on.
	Kind     string
	Title    string
	Detail   string
	RaisedAt time.Time
}

// Source is a Hub module that raises Alerts. It returns all the Alerts it
// currently raises, dismissed or not, each with a stable ID.
type Source interface {
	Alerts(ctx context.Context) ([]Alert, error)
}

// ErrNotFound: no such Alert is raised.
var ErrNotFound = errors.New("alerts: no such alert")

// Service is the Alerts list.
type Service struct {
	db      *pgxpool.Pool
	sources []Source
}

// New returns the Alerts list gathered from sources.
func New(db *pgxpool.Pool, sources ...Source) *Service {
	return &Service{db: db, sources: sources}
}

// List returns the Alerts not yet dismissed, newest first.
func (s *Service) List(ctx context.Context) ([]Alert, error) {
	all, err := s.raised(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(all))
	for i, a := range all {
		ids[i] = a.ID
	}
	var dismissed []string
	rows, err := s.db.Query(ctx, `SELECT id FROM dismissed_alerts WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("alerts: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("alerts: %w", err)
		}
		dismissed = append(dismissed, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("alerts: %w", err)
	}
	out := slices.DeleteFunc(all, func(a Alert) bool { return slices.Contains(dismissed, a.ID) })
	slices.SortStableFunc(out, func(a, b Alert) int { return b.RaisedAt.Compare(a.RaisedAt) })
	return out, nil
}

// Dismiss takes an Alert off the list for good. by names the Admin.
func (s *Service) Dismiss(ctx context.Context, id, by string) error {
	all, err := s.raised(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(a Alert) bool { return a.ID == id }) {
		return ErrNotFound
	}
	_, err = s.db.Exec(ctx, `INSERT INTO dismissed_alerts (id, dismissed_by) VALUES ($1, $2)
		ON CONFLICT (id) DO NOTHING`, id, by)
	if err != nil {
		return fmt.Errorf("alerts: %w", err)
	}
	return nil
}

func (s *Service) raised(ctx context.Context) ([]Alert, error) {
	var all []Alert
	for i, src := range s.sources {
		as, err := src.Alerts(ctx)
		if err != nil {
			// One broken Source must not hide the others' Alerts.
			all = append(all, Alert{ID: fmt.Sprintf("source-%d-failed", i), Kind: "alerts_unavailable",
				Title: "Some problems could not be checked", Detail: err.Error(), RaisedAt: time.Now()})
			continue
		}
		all = append(all, as...)
	}
	return all, nil
}
