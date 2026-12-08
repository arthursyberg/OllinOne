package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SessionInfo is one place a User is signed in, as they see it.
type SessionInfo struct {
	ID         int64
	Current    bool
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// ListSessions returns where u is signed in. current is the token of the
// session asking, so it can be marked.
func (s *Service) ListSessions(ctx context.Context, u User, current string) ([]SessionInfo, error) {
	rows, err := s.db.Query(ctx, `SELECT id, token_hash = $2, user_agent, created_at, last_seen_at
		FROM sessions WHERE user_id = $1 AND expires_at > now() ORDER BY last_seen_at DESC`,
		u.ID, tokenHash(current))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SessionInfo, error) {
		var i SessionInfo
		err := r.Scan(&i.ID, &i.Current, &i.UserAgent, &i.CreatedAt, &i.LastSeenAt)
		return i, err
	})
}

// RevokeSession signs u out of one of their sessions.
func (s *Service) RevokeSession(ctx context.Context, u User, id int64) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id = $2`, u.ID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ChangePassword sets a new password for u after checking their current
// one, and signs them out everywhere except the session with token keep.
func (s *Service) ChangePassword(ctx context.Context, u User, current, next, keep string) error {
	if err := validatePassword(next); err != nil {
		return err
	}
	hash, err := hashPassword(next)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var old string
		err := tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, u.ID).Scan(&old)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		ok, err := checkPassword(old, current)
		if err != nil {
			return err
		}
		if !ok {
			return ErrBadCredentials
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, u.ID, hash); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, u.ID, tokenHash(keep))
		return err
	})
}

// UserByID returns the User with the given id, or ErrNotFound.
func (s *Service) UserByID(ctx context.Context, id int64) (User, error) {
	var u User
	err := s.db.QueryRow(ctx, `SELECT id, username, role, totp_secret IS NOT NULL FROM users WHERE id = $1 AND deleted_at IS NULL`,
		id).Scan(&u.ID, &u.Username, &u.Role, &u.SecondFactor)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}
