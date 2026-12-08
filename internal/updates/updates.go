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
	"os"
	"strings"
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

// Alerts raises one Alert for every update that was rolled back.
func (r Reader) Alerts(context.Context) ([]alerts.Alert, error) {
	s, err := r.Status()
	if err != nil {
		return nil, err
	}
	var out []alerts.Alert
	for _, u := range s.History {
		var a alerts.Alert
		switch u.Outcome {
		case "rolled-back":
			a.Title = fmt.Sprintf("Update to OllinOne %s failed and was rolled back", u.To)
			a.Detail = "The Hub is running " + releaseName(u.From) + " again, with its data as it was before the update. The Core will not try " + u.To + " again and will update when a newer release is out. What went wrong: " + u.Reason
		case "rollback-failed":
			a.Title = fmt.Sprintf("Update to OllinOne %s failed and could not be rolled back", u.To)
			a.Detail = "Some of the Hub's services may not be running. Restarting the Core starts the release it last ran. What went wrong: " + u.Reason
		default:
			continue
		}
		a.ID = fmt.Sprintf("update-%s-%d", u.To, u.StartedAt.Unix())
		a.Kind = strings.ReplaceAll("update_"+u.Outcome, "-", "_")
		a.RaisedAt = u.FinishedAt
		out = append(out, a)
	}
	return out, nil
}

func releaseName(v string) string {
	if v == "" {
		return "the release it was installed with"
	}
	return "OllinOne " + v
}
