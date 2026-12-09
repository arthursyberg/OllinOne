package sshkey

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrSetupStepTaken means first-run setup's SSH step is over: it was
// taken (a key set, or skipped) or the Hub is past setup. The key is
// changed in settings from then on.
var ErrSetupStepTaken = errors.New("the SSH step of setup is over: change the key in settings")

// DefaultSetupWindow is how long after the first Admin is created setup
// still offers its SSH step.
const DefaultSetupWindow = time.Hour

// Store keeps the repair key in the file the Core's sshd reads, and
// remembers whether first-run setup's SSH step was taken.
//
// The file is the only copy of the key, so what the Hub shows is what sshd
// allows. It holds one key line, or does not exist when there is no key.
type Store struct {
	path        string
	db          *pgxpool.Pool
	setupWindow time.Duration
}

// NewStore keeps the key at path, in a directory the Hub may write and
// sshd reads; db remembers the setup step, which stays open for
// setupWindow after the first Admin is created (zero means
// DefaultSetupWindow).
func NewStore(path string, db *pgxpool.Pool, setupWindow time.Duration) *Store {
	if setupWindow <= 0 {
		setupWindow = DefaultSetupWindow
	}
	return &Store{path: path, db: db, setupWindow: setupWindow}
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
	_, err = tmp.WriteString(k.Line + "\n")
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path)
	}
	if err != nil {
		return fmt.Errorf("sshkey: %w", err)
	}
	return nil
}

// setupStepOpen is true while first-run setup offers its SSH step: the
// first Admin exists, alone, still without a second factor and created
// less than the setup window ago ($1, in seconds), and the step was not
// taken. The step needs no second factor, so it closes for good as soon
// as the Hub is past setup: from then on only settings, which need one,
// change the key.
const setupStepOpen = `EXISTS (SELECT 1 FROM users WHERE role = 'admin'
		AND created_at > now() - make_interval(secs => $1))
	AND (SELECT count(*) FROM users) = 1
	AND NOT EXISTS (SELECT 1 FROM users WHERE totp_secret IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM ssh_setup_step)`

// SetupStepOpen reports whether first-run setup still offers its SSH step.
func (s *Store) SetupStepOpen(ctx context.Context) (bool, error) {
	var open bool
	err := s.db.QueryRow(ctx, `SELECT `+setupStepOpen, s.setupWindow.Seconds()).Scan(&open)
	if err != nil {
		return false, fmt.Errorf("sshkey: %w", err)
	}
	return open, nil
}

// TakeSetupStep closes setup's SSH step with pasted as the key. A refused
// key leaves the step open.
func (s *Store) TakeSetupStep(ctx context.Context, pasted string) (Key, error) {
	k, err := Parse(pasted)
	if err != nil {
		return Key{}, err
	}
	return k, s.closeSetupStep(ctx, func() error { return s.write(k) })
}

// SkipSetupStep closes setup's SSH step leaving no key.
func (s *Store) SkipSetupStep(ctx context.Context) error {
	return s.closeSetupStep(ctx, func() error { return nil })
}

// closeSetupStep closes the step if it is open and runs then, inside the
// same transaction: if then fails, the step stays open to try again.
func (s *Store) closeSetupStep(ctx context.Context, then func() error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Serialise with another browser taking the step at once.
		if _, err := tx.Exec(ctx, `LOCK TABLE ssh_setup_step IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO ssh_setup_step (singleton) SELECT true WHERE `+setupStepOpen,
			s.setupWindow.Seconds())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrSetupStepTaken
		}
		return then()
	})
}
