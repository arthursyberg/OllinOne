package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ErrBadRecoveryCode is a recovery code that is not the Recovery Kit's.
var ErrBadRecoveryCode = errors.New("that is not the recovery code from your Recovery Kit")

// CheckRecoveryCode checks code against the Recovery Kit's recovery code,
// as Tunnel Repair asks for it instead of a password, which would cross
// the home network unencrypted. The code stays valid: it is not used up.
// Wrong codes are counted for the whole Hub, not per address, since anyone
// on the home network can change theirs: maxWrongCodes in a row pause the
// check for lockout, and while it is paused even the right code gets
// ErrTooManyAttempts. A wrong code is ErrBadRecoveryCode.
func (s *Service) CheckRecoveryCode(ctx context.Context, code string) error {
	// verdict is kept apart from the transaction's error, so a wrong code's
	// count is committed. FOR UPDATE makes parallel guesses take turns.
	var verdict error
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var stored []byte
		var locked bool
		err := tx.QueryRow(ctx, `SELECT code_hash, coalesce(locked_until > now(), false)
			FROM admin_recovery_code FOR UPDATE`).Scan(&stored, &locked)
		if errors.Is(err, pgx.ErrNoRows) {
			verdict = ErrBadRecoveryCode
			return nil
		}
		if err != nil {
			return err
		}
		if locked {
			verdict = ErrTooManyAttempts
			return nil
		}
		if equalHash(tokenHash(normalizeRecoveryCode(code)), stored) {
			_, err := tx.Exec(ctx, `UPDATE admin_recovery_code SET failures = 0, locked_until = NULL`)
			return err
		}
		verdict = ErrBadRecoveryCode
		err = tx.QueryRow(ctx, `UPDATE admin_recovery_code SET
				failures = CASE WHEN failures + 1 >= $1 THEN 0 ELSE failures + 1 END,
				locked_until = CASE WHEN failures + 1 >= $1
					THEN now() + make_interval(secs => $2) ELSE locked_until END
			RETURNING coalesce(locked_until > now(), false)`, maxWrongCodes, lockout.Seconds()).Scan(&locked)
		if locked {
			verdict = ErrTooManyAttempts
		}
		return err
	})
	if err != nil {
		return err
	}
	return verdict
}
