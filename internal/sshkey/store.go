package sshkey

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrSetupStepTaken means first-run setup's SSH step is over: it was
// taken (a key set, or skipped) or the Hub is past setup. The key is
// changed in settings from then on.
var ErrSetupStepTaken = errors.New("the SSH step of setup is over: change the key in settings")

// Store keeps the repair key in the file the Core's sshd reads, and
// remembers whether first-run setup's SSH step was taken.
//
// The file is the only copy of the key, so what the Hub shows is what sshd
// allows. It holds one key line, or does not exist when there is no key.
type Store struct {
	path string
	db   *pgxpool.Pool
}

// NewStore keeps the key at path, in a directory the Hub may write and
// sshd reads; db remembers the setup step.
func NewStore(path string, db *pgxpool.Pool) *Store {
	return &Store{path: path, db: db}
}

// Current is the allowed key, or nil when there is none.
func (s *Store) Current() (*Key, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sshkey: %w", err)
	}
	if len(b) == 0 {
		return nil, nil
	}
	k, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("sshkey: %s holds no valid key: %w", s.path, err)
	}
	return &k, nil
}

// Set checks pasted and makes it the one allowed key, replacing any other.
func (s *Store) Set(pasted string) (Key, error) {
	k, err := Parse(pasted)
	if err != nil {
		return Key{}, err
	}
	return k, s.write(k)
}

// Remove leaves no key, so nobody can log in over SSH.
func (s *Store) Remove() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sshkey: %w", err)
	}
	return nil
}

// write replaces the file in one step, so sshd never reads half a key.
// Public keys are not secret: sshd reads the file as an unprivileged user.
func (s *Store) write(k Key) error {
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".authorized_keys-*")
	if err != nil {
		return fmt.Errorf("sshkey: %w", err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.WriteString(k.Line + "\n"); err != nil {
		tmp.Close()
		return fmt.Errorf("sshkey: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("sshkey: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sshkey: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("sshkey: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("sshkey: %w", err)
	}
	return nil
}

// setupStepOpen is true while first-run setup offers its SSH step: the
// first Admin exists, alone and still without a second factor, and the
// step was not taken. The step needs no second factor, so it closes for
// good as soon as the Hub is past setup: from then on only settings, which
// need one, change the key.
const setupStepOpen = `EXISTS (SELECT 1 FROM users WHERE role = 'admin')
	AND (SELECT count(*) FROM users) = 1
	AND NOT EXISTS (SELECT 1 FROM users WHERE totp_secret IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM ssh_setup_step)`

// SetupStepOpen reports whether first-run setup still offers its SSH step.
func (s *Store) SetupStepOpen(ctx context.Context) (bool, error) {
	var open bool
	err := s.db.QueryRow(ctx, `SELECT `+setupStepOpen).Scan(&open)
	if err != nil {
		return false, fmt.Errorf("sshkey: %w", err)
	}
	return open, nil
}

// TakeSetupStep closes setup's SSH step, setting pasted as the key, or
// leaving no key when skip is true. A refused key leaves the step open.
func (s *Store) TakeSetupStep(ctx context.Context, pasted string, skip bool) (*Key, error) {
	var k *Key
	if !skip {
		parsed, err := Parse(pasted)
		if err != nil {
			return nil, err
		}
		k = &parsed
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Serialise with another browser taking the step at once.
		if _, err := tx.Exec(ctx, `LOCK TABLE ssh_setup_step IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO ssh_setup_step (singleton) SELECT true WHERE `+setupStepOpen)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrSetupStepTaken
		}
		// Written inside the transaction: if writing fails, the step
		// stays open to try again.
		if k != nil {
			return s.write(*k)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return k, nil
}
