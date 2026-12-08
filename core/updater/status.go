package updater

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Status is the status file: what the Hub shows Admins about updates.
type Status struct {
	// Release is the running Release's version; empty until the Core
	// first updates.
	Release string `json:"release"`
	// CheckedAt is when the Core last checked for a Release, and
	// CheckError why that check or the update after it failed.
	CheckedAt  time.Time `json:"checkedAt"`
	CheckError string    `json:"checkError,omitempty"`
	// History lists updates, newest first.
	History []Update `json:"history"`
	// RolledBack lists versions this Core rolled back and will not try again.
	RolledBack []string `json:"rolledBack,omitempty"`
	// Pending is an update under way, or one a power cut or shutdown
	// interrupted, which the next Run finishes.
	Pending *Pending `json:"pending,omitempty"`
}

// Pending is an update not yet settled.
type Pending struct {
	From      Release   `json:"from"`
	To        Release   `json:"to"`
	StartedAt time.Time `json:"startedAt"`
	// RollingBack: To failed to start, for Reason, and From is being
	// started again.
	RollingBack bool   `json:"rollingBack,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// Update is one attempt to move to a Release.
type Update struct {
	From       string    `json:"from"`
	To         string    `json:"to"`
	Notes      string    `json:"notes,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Outcome    Outcome   `json:"outcome"`
	// Reason is why the Release failed, for rolled-back updates.
	Reason string `json:"reason,omitempty"`
}

// Outcome is how an Update ended.
type Outcome string

const (
	// OutcomeUpdated: the new Release runs.
	OutcomeUpdated Outcome = "updated"
	// OutcomeRolledBack: the new Release failed to start and the previous
	// one runs again, with the Hub's database as it was before.
	OutcomeRolledBack Outcome = "rolled-back"
	// OutcomeRollbackFailed: neither Release could be started.
	OutcomeRollbackFailed Outcome = "rollback-failed"
)

// ReadStatus reads the status file; a missing file is an empty Status.
func ReadStatus(path string) (Status, error) {
	var s Status
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// writeStatus writes the status file world-readable: it holds versions and
// failure reasons, no secrets, and the Hub runs as another user.
func writeStatus(path string, s Status) error {
	if s.History == nil {
		s.History = []Update{}
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'), 0o644)
}

// writeAtomic replaces path with data, so a reader never sees half a file.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
