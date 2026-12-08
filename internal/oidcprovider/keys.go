package oidcprovider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// keys are the Provider's signing key and the key that encrypts its
// opaque access tokens and codes.
type keys struct {
	signing *rsa.PrivateKey
	keyID   string
	crypto  [32]byte
}

// loadOrCreateKeys reads the Provider's keys from the Hub's database,
// making them on first start.
func loadOrCreateKeys(ctx context.Context, db *pgxpool.Pool) (*keys, error) {
	k, err := readKeys(ctx, db)
	if err == nil {
		return k, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	signing, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(signing)
	if err != nil {
		return nil, err
	}
	var crypto [32]byte
	if _, err := rand.Read(crypto[:]); err != nil {
		return nil, err
	}
	// Two Hubs starting at once must agree on one set of keys.
	if _, err := db.Exec(ctx, `INSERT INTO oidc_keys (signing_key_id, signing_key_pem, crypto_key)
		VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		newID(), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), crypto[:]); err != nil {
		return nil, fmt.Errorf("oidcprovider: storing keys: %w", err)
	}
	return readKeys(ctx, db)
}

func readKeys(ctx context.Context, db *pgxpool.Pool) (*keys, error) {
	var k keys
	var keyPEM string
	var crypto []byte
	err := db.QueryRow(ctx, `SELECT signing_key_id, signing_key_pem, crypto_key FROM oidc_keys`).
		Scan(&k.keyID, &keyPEM, &crypto)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, errors.New("oidcprovider: the stored signing key is not PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("oidcprovider: the stored signing key: %w", err)
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("oidcprovider: the stored signing key is not RSA")
	}
	k.signing = rsaKey
	copy(k.crypto[:], crypto)
	return &k, nil
}

// signingKey is the private key as op.SigningKey.
type signingKey struct{ k *keys }

func (s signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.RS256 }
func (s signingKey) Key() any                                    { return s.k.signing }
func (s signingKey) ID() string                                  { return s.k.keyID }

// publicKey is the public half as op.Key, served at the keys endpoint.
type publicKey struct{ k *keys }

func (p publicKey) ID() string                         { return p.k.keyID }
func (p publicKey) Algorithm() jose.SignatureAlgorithm { return jose.RS256 }
func (p publicKey) Use() string                        { return "sig" }
func (p publicKey) Key() any                           { return &p.k.signing.PublicKey }
