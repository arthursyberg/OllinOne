package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// UserDeletionGrace is how long an Admin may undo a User Deletion. After
// it, everything of the User's is erased.
const UserDeletionGrace = 24 * time.Hour

var (
	// ErrDeleteSelf refuses an Admin deleting themselves: another
	// Admin must, so nobody locks themselves out by mistake.
	ErrDeleteSelf = errors.New("you cannot delete yourself; ask another Admin")
	// ErrUndoTooLate means the undo window has ended and the User is, or
	// is being, erased.
	ErrUndoTooLate = errors.New("this User Deletion can no longer be undone")
)

// Deletion is a User Deletion as Identity records it.
type Deletion struct {
	// UserID is the deleted User's id, which is also their OIDC subject:
	// Apps know them by it.
	UserID int64
	// Username is empty once the User is erased.
	Username  string
	DeletedBy string
	DeletedAt time.Time
	// EraseAt is when the undo window ends.
	EraseAt time.Time
	// ErasedAt is when the User's record went, or nil while it can still
	// be undone.
	ErasedAt *time.Time
}

// DeleteUser starts a User Deletion: the User is signed out everywhere at
// once (their Hub sessions, App sign-ins, and connected phones) and can no
// longer sign in. An Admin may undo it until grace has passed; then
// EraseDue removes them. It refuses to delete the last Admin or the Admin
// asking.
func (s *Service) DeleteUser(ctx context.Context, by User, username string, grace time.Duration) (Deletion, error) {
	var d Deletion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		admins, err := lockAdmins(ctx, tx)
		if err != nil {
			return err
		}
		var role Role
		err = tx.QueryRow(ctx, `SELECT id, username, role FROM users
			WHERE username = $1 AND deleted_at IS NULL FOR UPDATE`, username).Scan(&d.UserID, &d.Username, &role)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if d.UserID == by.ID {
			return ErrDeleteSelf
		}
		if role == RoleAdmin && admins == 1 {
			return ErrLastAdmin
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET deleted_at = now() WHERE id = $1`, d.UserID); err != nil {
			return err
		}
		if err := signOutEverywhere(ctx, tx, d.UserID); err != nil {
			return err
		}
		d.DeletedBy = by.Username
		return tx.QueryRow(ctx, `INSERT INTO user_deletions (user_id, username, deleted_by, erase_at)
			VALUES ($1, $2, $3, now() + make_interval(secs => $4)) RETURNING deleted_at, erase_at`,
			d.UserID, d.Username, by.ID, grace.Seconds()).Scan(&d.DeletedAt, &d.EraseAt)
	})
	return d, err
}

// signOutEverywhere ends every way userID is signed in: Hub sessions,
// App sign-ins in progress and done, and connected phones, whose tokens
// go with their devices. Pending links for them stop working too.
func signOutEverywhere(ctx context.Context, tx pgx.Tx, userID int64) error {
	for _, q := range []string{
		`DELETE FROM sessions WHERE user_id = $1`,
		`DELETE FROM devices WHERE user_id = $1`,
		`DELETE FROM pairing_codes WHERE user_id = $1`,
		`DELETE FROM oidc_access_tokens WHERE user_id = $1`,
		`DELETE FROM oidc_refresh_tokens WHERE user_id = $1`,
		`DELETE FROM oidc_auth_requests WHERE user_id = $1`,
		`DELETE FROM password_resets WHERE user_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, userID); err != nil {
			return err
		}
	}
	return nil
}

// UndoDeletion brings a deleted User back while the undo window is open. They sign in again as before; their phones must pair again.
func (s *Service) UndoDeletion(ctx context.Context, userID int64) (UserInfo, error) {
	var u UserInfo
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var open bool
		err := tx.QueryRow(ctx, `SELECT erased_at IS NULL AND erase_at > now() FROM user_deletions
			WHERE user_id = $1 FOR UPDATE`, userID).Scan(&open)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !open {
			return ErrUndoTooLate
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_deletions WHERE user_id = $1`, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE users SET deleted_at = NULL WHERE id = $1
			RETURNING username, role, totp_secret IS NOT NULL, created_at, last_sign_in_at`,
			userID).Scan(&u.Username, &u.Role, &u.SecondFactor, &u.CreatedAt, &u.LastSignInAt)
	})
	return u, err
}

// EraseDue erases every User whose undo window has ended: their record
// goes, with everything the Hub kept of theirs, and their username leaves
// the deletion record. erased runs in the same transaction for each, so
// the notices to Apps are queued exactly when the User is erased. It
// returns how many Users it erased.
func (s *Service) EraseDue(ctx context.Context, erased func(ctx context.Context, tx pgx.Tx, userID int64) error) (int, error) {
	n := 0
	for {
		done := false
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			var id int64
			err := tx.QueryRow(ctx, `SELECT user_id FROM user_deletions
				WHERE erased_at IS NULL AND erase_at <= now()
				ORDER BY erase_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				done = true
				return nil
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE user_deletions SET erased_at = now(), username = NULL
				WHERE user_id = $1`, id); err != nil {
				return err
			}
			return erased(ctx, tx, id)
		})
		if err != nil || done {
			return n, err
		}
		n++
	}
}

// Deletions lists every User Deletion, newest first: those that can still
// be undone and the deleted-User list.
func (s *Service) Deletions(ctx context.Context) ([]Deletion, error) {
	rows, err := s.db.Query(ctx, `SELECT d.user_id, coalesce(d.username, ''), coalesce(u.username, ''),
			d.deleted_at, d.erase_at, d.erased_at
		FROM user_deletions d LEFT JOIN users u ON u.id = d.deleted_by
		ORDER BY d.deleted_at DESC, d.user_id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Deletion, error) {
		var d Deletion
		err := r.Scan(&d.UserID, &d.Username, &d.DeletedBy, &d.DeletedAt, &d.EraseAt, &d.ErasedAt)
		return d, err
	})
}
