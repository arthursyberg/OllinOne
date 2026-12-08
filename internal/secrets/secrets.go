// Package secrets is the Hub's Secrets module: it generates every App's
// credentials and keys, keeps them in the Hub's database encrypted at
// rest, and hands them back when the App's containers are started.
//
// The encryption key is a file the Hub makes on first start, on a volume
// of the encrypted data disk and outside the database, so a copy of the
// database alone reveals no secret.
//
// A secret generated during an install stays "pending" until the install
// keeps it (Keep). DropPending forgets what is still pending, so a failed
// install leaves no secret behind. Kept secrets belong to App Data: they
// outlive the App's installation, so installing it again finds the same
// credentials and keys.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// keySize is the length of the encryption key: AES-256.
const keySize = 32

// Box seals and opens values with the Hub's encryption key (AES-256-GCM).
// Each value is sealed for a label, such as the App and name it belongs
// to, and opens only for the same label, so a sealed value copied to
// another row does not open there.
type Box struct{ aead cipher.AEAD }

// LoadOrCreateKey reads the encryption key at path, creating the file with
// a new random key (readable only by the Hub) when there is none.
func LoadOrCreateKey(path string) (*Box, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("secrets: key %s: %w", path, err)
	}
	if len(key) != keySize {
		return nil, fmt.Errorf("secrets: key %s holds %d bytes, want %d", path, len(key), keySize)
	}
	return NewBox(key)
}

func createKey(path string) ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// Written whole under another name, then renamed, so a Hub stopped
	// halfway never leaves a short key that would lock its secrets away.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".key-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	// Link, not rename: if another Hub process made the key meanwhile,
	// keep its key rather than replace it.
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return os.ReadFile(path)
		}
		return nil, err
	}
	return key, nil
}

// NewBox returns a Box using key, which must be 32 bytes.
func NewBox(key []byte) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts value for label. The result holds a fresh random nonce, so
// sealing the same value twice gives different results.
func (b *Box) Seal(label, value string) []byte {
	nonce := make([]byte, b.aead.NonceSize(), b.aead.NonceSize()+len(value)+b.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b.aead.Seal(nonce, nonce, []byte(value), []byte(label))
}

// ErrCorrupt means a sealed value does not open: it was changed, sealed
// for another label, or sealed with another key.
var ErrCorrupt = errors.New("secrets: a sealed value does not open with this key and label")

// Open decrypts a value Seal made for label.
func (b *Box) Open(label string, sealed []byte) (string, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return "", ErrCorrupt
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(label))
	if err != nil {
		return "", ErrCorrupt
	}
	return string(plain), nil
}

// Store keeps every App's generated secrets in the Hub's database, sealed
// by its Box.
type Store struct {
	db  *pgxpool.Pool
	box *Box
}

// NewStore returns a Store over the Hub's database.
func NewStore(db *pgxpool.Pool, box *Box) *Store { return &Store{db: db, box: box} }

// SealSetting seals the value of an App's setting of type secret, which
// the Hub keeps with the App's other settings.
func (s *Store) SealSetting(appID, key, value string) []byte {
	return s.box.Seal(label(appID, "setting:"+key), value)
}

// OpenSetting opens a value SealSetting sealed.
func (s *Store) OpenSetting(appID, key string, sealed []byte) (string, error) {
	return s.box.Open(label(appID, "setting:"+key), sealed)
}

func label(appID, name string) string { return appID + "\x00" + name }

// Ensure returns the App's secret called name, generating it when the App
// has none: 32 random bytes, written as 64 hexadecimal digits, so it is
// safe in a URL, a shell or a configuration file. A secret generated here
// stays pending until Keep.
func (s *Store) Ensure(ctx context.Context, appID, name string) (string, error) {
	var sealed []byte
	err := s.db.QueryRow(ctx, `SELECT sealed FROM app_secrets WHERE app_id = $1 AND name = $2`,
		appID, name).Scan(&sealed)
	if err == nil {
		return s.box.Open(label(appID, name), sealed)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("secrets: %w", err)
	}
	value, err := Generate()
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO app_secrets (app_id, name, sealed, pending) VALUES ($1, $2, $3, true)`,
		appID, name, s.box.Seal(label(appID, name), value)); err != nil {
		return "", fmt.Errorf("secrets: %w", err)
	}
	return value, nil
}

// Keep marks the App's pending secrets as App Data that outlives this
// install.
func (s *Store) Keep(ctx context.Context, appID string) error {
	_, err := s.db.Exec(ctx, `UPDATE app_secrets SET pending = false WHERE app_id = $1`, appID)
	return err
}

// DropPending forgets the secrets an unfinished install of the App
// generated. It is safe to repeat.
func (s *Store) DropPending(ctx context.Context, appID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM app_secrets WHERE app_id = $1 AND pending`, appID)
	return err
}

// Generate returns a new random secret: 32 random bytes as 64 hexadecimal
// digits.
func Generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Purge forgets every secret the App has, kept or pending: once the App
// Data they open is gone, nothing needs them.
func (s *Store) Purge(ctx context.Context, appID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM app_secrets WHERE app_id = $1`, appID)
	return err
}

// Sealed is one of an App's kept secrets as the Hub stores it: sealed
// with the Hub's key, for its App and name.
type Sealed struct {
	Name   string `json:"name"`
	Sealed []byte `json:"sealed"`
}

// Kept returns the App's kept secrets, still sealed, for a backup.
func (s *Store) Kept(ctx context.Context, appID string) ([]Sealed, error) {
	rows, err := s.db.Query(ctx, `SELECT name, sealed FROM app_secrets WHERE app_id = $1 AND NOT pending ORDER BY name`, appID)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Sealed, error) {
		var x Sealed
		return x, r.Scan(&x.Name, &x.Sealed)
	})
}

// Restore puts back secrets Kept returned for the App, replacing the ones
// of the same name, so the App Data restored with them opens again. Each
// must open with the Hub's key, or none is written.
func (s *Store) Restore(ctx context.Context, appID string, kept []Sealed) error {
	if err := s.Verify(appID, kept); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, x := range kept {
			if _, err := tx.Exec(ctx, `INSERT INTO app_secrets (app_id, name, sealed, pending) VALUES ($1, $2, $3, false)
				ON CONFLICT (app_id, name) DO UPDATE SET sealed = excluded.sealed, pending = false`,
				appID, x.Name, x.Sealed); err != nil {
				return fmt.Errorf("secrets: %w", err)
			}
		}
		return nil
	})
}

// Verify checks that every secret Kept returned for the App opens with
// the Hub's key, as a test restore does without writing them back.
func (s *Store) Verify(appID string, kept []Sealed) error {
	for _, x := range kept {
		if _, err := s.box.Open(label(appID, x.Name), x.Sealed); err != nil {
			return fmt.Errorf("secrets: %s does not open with this Hub's key: %w", x.Name, err)
		}
	}
	return nil
}

// SealHub seals a secret of the Hub's own, such as a backup destination's
// password, which the module that owns it keeps with its settings. name
// says what it is; App ids are never empty, so it cannot open as an App's.
func (s *Store) SealHub(name, value string) []byte {
	return s.box.Seal(label("", "hub:"+name), value)
}

// OpenHub opens a secret SealHub sealed for name.
func (s *Store) OpenHub(name string, sealed []byte) (string, error) {
	return s.box.Open(label("", "hub:"+name), sealed)
}
