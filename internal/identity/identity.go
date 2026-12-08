// Package identity is the Hub's Identity module: Users and Admins, their
// passwords and sessions, and first-run setup, which creates the first
// Admin and the Recovery Kit.
package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Role is what a User may do on the Hub.
type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

// User is a person with an account on the Hub.
type User struct {
	ID       int64
	Username string
	Role     Role
}

// Session is a signed-in User on one device. Token is the secret the
// device presents; the Hub keeps only its hash.
type Session struct {
	Token   string
	User    User
	Expires time.Time
}

// RecoveryKit is the set of emergency keys the Admin keeps outside the Hub.
// Identity fills in the Admin recovery code; the API adds the disk's
// recovery key left by the Core installer, and the Backup module will add
// the backup encryption key.
type RecoveryKit struct {
	RecoveryCode string
}

// PendingSetup is first-run setup waiting for the Admin to confirm they
// saved the Recovery Kit.
type PendingSetup struct {
	Token       string
	RecoveryKit RecoveryKit
}

var (
	ErrSetupCompleted          = errors.New("first-run setup is already completed")
	ErrSetupNotStarted         = errors.New("first-run setup was not started or has expired")
	ErrRecoveryKitNotConfirmed = errors.New("the Recovery Kit was not confirmed")
	ErrBadCredentials          = errors.New("wrong username or password")
	ErrNoSession               = errors.New("not signed in")
)

// InvalidError is a rejected input, with a stable code for API clients.
type InvalidError struct {
	Code    string
	Message string
}

func (e *InvalidError) Error() string { return e.Message }

const (
	minPasswordLength = 12
	maxPasswordLength = 1024
	// SessionLifetime is how long a sign-in lasts.
	SessionLifetime = 30 * 24 * time.Hour
	setupLifetime   = time.Hour
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Service is the Identity module.
type Service struct {
	db *pgxpool.Pool
}

// New returns the Identity module backed by the Hub's database.
func New(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

// SetupOpen reports whether first-run setup is still possible: no Admin
// exists yet.
func (s *Service) SetupOpen(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin')`).Scan(&exists)
	return !exists, err
}

// StartSetup begins first-run setup for the would-be first Admin and
// returns their Recovery Kit. Nothing is usable until CompleteSetup; a new
// StartSetup replaces an unfinished one, so a closed browser tab never
// locks the Hub.
func (s *Service) StartSetup(ctx context.Context, username, password string) (PendingSetup, error) {
	if err := validateCredentials(username, password); err != nil {
		return PendingSetup{}, err
	}
	open, err := s.SetupOpen(ctx)
	if err != nil {
		return PendingSetup{}, err
	}
	if !open {
		return PendingSetup{}, ErrSetupCompleted
	}
	hash, err := hashPassword(password)
	if err != nil {
		return PendingSetup{}, err
	}
	p := PendingSetup{Token: newToken(), RecoveryKit: RecoveryKit{RecoveryCode: newRecoveryCode()}}
	_, err = s.db.Exec(ctx, `INSERT INTO setup_pending
			(username, password_hash, recovery_code_hash, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))
		ON CONFLICT (id) DO UPDATE SET username = EXCLUDED.username,
			password_hash = EXCLUDED.password_hash,
			recovery_code_hash = EXCLUDED.recovery_code_hash,
			token_hash = EXCLUDED.token_hash,
			expires_at = EXCLUDED.expires_at`,
		username, hash, tokenHash(normalizeRecoveryCode(p.RecoveryKit.RecoveryCode)),
		tokenHash(p.Token), setupLifetime.Seconds())
	if err != nil {
		return PendingSetup{}, fmt.Errorf("identity: %w", err)
	}
	return p, nil
}

// CompleteSetup finishes first-run setup once the Admin proves they saved
// the Recovery Kit by typing its recovery code back. It creates the first
// Admin and signs them in.
func (s *Service) CompleteSetup(ctx context.Context, setupToken, recoveryCode string) (Session, error) {
	var session Session
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Serialise completions so two browsers cannot both create an Admin.
		if _, err := tx.Exec(ctx, `LOCK TABLE setup_pending IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		var adminExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin')`).Scan(&adminExists); err != nil {
			return err
		}
		if adminExists {
			return ErrSetupCompleted
		}
		var username, passwordHash string
		var codeHash []byte
		err := tx.QueryRow(ctx, `SELECT username, password_hash, recovery_code_hash FROM setup_pending
			WHERE token_hash = $1 AND expires_at > now()`, tokenHash(setupToken)).Scan(&username, &passwordHash, &codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSetupNotStarted
		}
		if err != nil {
			return err
		}
		if recoveryCode == "" || !equalHash(tokenHash(normalizeRecoveryCode(recoveryCode)), codeHash) {
			return ErrRecoveryKitNotConfirmed
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO users (username, password_hash, role, last_sign_in_at)
			VALUES ($1, $2, 'admin', now()) RETURNING id`, username, passwordHash).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO admin_recovery_code (code_hash) VALUES ($1)
			ON CONFLICT (id) DO UPDATE SET code_hash = EXCLUDED.code_hash, created_at = now()`, codeHash); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM setup_pending`); err != nil {
			return err
		}
		session, err = createSession(ctx, tx, User{ID: id, Username: username, Role: RoleAdmin})
		return err
	})
	return session, err
}

// SignIn checks a User's password and starts a session.
func (s *Service) SignIn(ctx context.Context, username, password string) (Session, error) {
	var u User
	var hash string
	err := s.db.QueryRow(ctx, `SELECT id, username, role, password_hash FROM users WHERE username = $1`,
		username).Scan(&u.ID, &u.Username, &u.Role, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = checkPassword(dummyHash, password)
		return Session{}, ErrBadCredentials
	}
	if err != nil {
		return Session{}, err
	}
	ok, err := checkPassword(hash, password)
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, ErrBadCredentials
	}
	if _, err := s.db.Exec(ctx, `UPDATE users SET last_sign_in_at = now() WHERE id = $1`, u.ID); err != nil {
		return Session{}, err
	}
	return createSession(ctx, s.db, u)
}

// SessionUser returns the User a session token belongs to.
func (s *Service) SessionUser(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrNoSession
	}
	var u User
	err := s.db.QueryRow(ctx, `SELECT u.id, u.username, u.role FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash(token)).Scan(&u.ID, &u.Username, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoSession
	}
	return u, err
}

// SignOut ends a session. Ending an unknown session is not an error.
func (s *Service) SignOut(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash(token))
	return err
}

func createSession(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, u User) (Session, error) {
	token := newToken()
	var expires time.Time
	err := db.QueryRow(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, now() + make_interval(secs => $3)) RETURNING expires_at`,
		tokenHash(token), u.ID, SessionLifetime.Seconds()).Scan(&expires)
	if err != nil {
		return Session{}, fmt.Errorf("identity: %w", err)
	}
	return Session{Token: token, User: u, Expires: expires}, nil
}

func validateCredentials(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return &InvalidError{Code: "invalid_username",
			Message: "a username is 1 to 63 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit"}
	}
	if n := utf8.RuneCountInString(password); n < minPasswordLength || len(password) > maxPasswordLength {
		return &InvalidError{Code: "weak_password",
			Message: fmt.Sprintf("a password needs at least %d characters", minPasswordLength)}
	}
	return nil
}
