// Package updates shows Admins how the Core keeps itself current.
//
// The Core, not the Hub, updates the platform (ADR 0008): ollinone-update
// (core/updater) runs on the Core every night and writes a status file the
// Hub reads, mounted read-only. This package reads that file and turns
// rolled-back updates into Alerts. The Hub never contacts OllinOne itself.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// Status is the Core's update status, as core/updater writes it.
type Status struct {
	// Release is the running Release; empty until the Core first updates.
	Release string `json:"release"`
	// CheckedAt is the last check for a Release; zero if there was none.
	CheckedAt  time.Time `json:"checkedAt"`
	CheckError string    `json:"checkError,omitempty"`
	// History lists updates, newest first.
	History []Update `json:"history"`
}

// Update is one attempt to move to a Release.
type Update struct {
	From       string    `json:"from"`
	To         string    `json:"to"`
	Notes      string    `json:"notes,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	// Outcome is "updated", "rolled-back" or "rollback-failed".
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}

// Reader reads the status file at Path.
type Reader struct {
	Path string
}

// Status reads the Core's update status. Off a Core, or before the first
// check, the file is missing and the Status is empty.
func (r Reader) Status() (Status, error) {
	s := Status{History: []Update{}}
	b, err := os.ReadFile(r.Path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("updates: %w", err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("updates: reading %s: %w", r.Path, err)
	}
	if s.History == nil {
		s.History = []Update{}
	}
	return s, nil
}

// Watcher raises an Alert for each update that failed since the Core last
// updated successfully, and clears it once a later Release installs.
type Watcher struct {
	Status Reader
	Alerts *alerts.Alerts
	Log    *slog.Logger
}

// Check reads the status file once and raises or clears the Alerts.
func (w *Watcher) Check(ctx context.Context) error {
	s, err := w.Status.Status()
	if err != nil {
		return err
	}
	open := map[alerts.Kind][]string{alerts.UpdateRolledBack: {}, alerts.UpdateRollbackFailed: {}}
	for _, u := range s.History { // newest first
		if u.Outcome == "updated" {
			break
		}
		var kind alerts.Kind
		var message string
		switch u.Outcome {
		case "rolled-back":
			kind = alerts.UpdateRolledBack
			message = fmt.Sprintf("The update to OllinOne %s failed to start and was rolled back: the Hub runs %s again, with its data as it was before. The Core will not try %s again and updates when a newer release is out. What went wrong: %s",
				u.To, releaseName(u.From), u.To, u.Reason)
		case "rollback-failed":
			kind = alerts.UpdateRollbackFailed
			message = fmt.Sprintf("The update to OllinOne %s failed to start, and going back to %s failed too, so some of the Hub's services may not be running. Restarting the Core tries again. What went wrong: %s",
				u.To, releaseName(u.From), u.Reason)
		default:
			continue
		}
		if err := w.Alerts.Raise(ctx, kind, u.To, message); err != nil {
			return err
		}
		open[kind] = append(open[kind], u.To)
	}
	for kind, keep := range open {
		if err := w.Alerts.ClearAllBut(ctx, kind, keep); err != nil {
			return err
		}
	}
	return nil
}

// Run checks every interval until ctx ends.
func (w *Watcher) Run(ctx context.Context, interval time.Duration) {
	alerts.Every(ctx, interval, func() {
		if err := w.Check(ctx); err != nil && ctx.Err() == nil {
			w.Log.Warn("checking the Core's updates", "err", err)
		}
	})
}

func releaseName(v string) string {
	if v == "" {
		return "the release it was installed with"
	}
	return "OllinOne " + v
}
