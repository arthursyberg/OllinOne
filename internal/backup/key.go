package backup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The backup encryption key: the password of every restic repository the
// Hub writes to. It is part of the Recovery Kit, so an Admin who lost the
// machine can still open the backups.

// keyEncoding is Crockford's base32, as for the recovery code: no I, L, O
// or U, so a key copied by hand from paper is not misread.
var keyEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// newKey returns a 200-bit key printed as eight groups of five.
func newKey() (string, error) {
	b := make([]byte, 25)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	raw := keyEncoding.EncodeToString(b)
	groups := make([]string, 0, 8)
	for i := 0; i < len(raw); i += 5 {
		groups = append(groups, raw[i:i+5])
	}
	return strings.Join(groups, "-"), nil
}

// NormalizeKey makes a typed key comparable with the printed one: case,
// spaces and dashes do not matter, and the letters Crockford base32 leaves
// out are read as the digits they look like.
func NormalizeKey(key string) string {
	r := strings.NewReplacer("-", "", " ", "", "\n", "", "\t", "", "I", "1", "L", "1", "O", "0")
	return r.Replace(strings.ToUpper(strings.TrimSpace(key)))
}

// LoadOrCreateKey reads the backup key at path, creating the file with a
// new key (readable only by the Hub) when there is none.
func LoadOrCreateKey(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createKey(path)
	}
	if err != nil {
		return "", fmt.Errorf("backup: key %s: %w", path, err)
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", fmt.Errorf("backup: key %s is empty", path)
	}
	return key, nil
}

func createKey(path string) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	// Written whole under another name, then renamed, so a Hub stopped
	// halfway never leaves a short key behind.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".backup-key-*")
	if err != nil {
		return "", fmt.Errorf("backup: key %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	// restic, run as root in the backup runner, reads it too.
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.WriteString(key)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return "", fmt.Errorf("backup: key %s: %w", path, err)
	}
	return key, nil
}

func keyHash(key string) []byte {
	sum := sha256.Sum256([]byte(NormalizeKey(key)))
	return sum[:]
}

// KeySaved reports whether an Admin confirmed saving the current backup
// key in their Recovery Kit.
func (b *Backup) KeySaved(ctx context.Context) (bool, error) {
	return keySaved(ctx, b.db, b.key)
}

func keySaved(ctx context.Context, db *pgxpool.Pool, key string) (bool, error) {
	var saved []byte
	err := db.QueryRow(ctx, `SELECT key_hash FROM backup_key_saved`).Scan(&saved)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(saved, keyHash(key)) == 1, nil
}

// ErrWrongKey means the key typed back is not the backup key.
var ErrWrongKey = errors.New("backup: that is not the backup key")

// ConfirmKeySaved records that an Admin saved the backup key, which they
// prove by typing it back.
func (b *Backup) ConfirmKeySaved(ctx context.Context, typed string) error {
	if subtle.ConstantTimeCompare([]byte(NormalizeKey(typed)), []byte(NormalizeKey(b.key))) != 1 {
		return ErrWrongKey
	}
	return b.MarkKeySaved(ctx)
}

// MarkKeySaved records that the Admin saved the current backup key, as
// first-run setup does once the Admin confirmed saving the whole Kit.
func (b *Backup) MarkKeySaved(ctx context.Context) error {
	_, err := b.db.Exec(ctx, `INSERT INTO backup_key_saved (id, key_hash) VALUES (true, $1)
		ON CONFLICT (id) DO UPDATE SET key_hash = excluded.key_hash, saved_at = now()`, keyHash(b.key))
	return err
}

// Key is the backup key, for the Recovery Kit.
func (b *Backup) Key() string { return b.key }
