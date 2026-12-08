package router

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CA is the Hub's own certificate authority. Caddy issues every
// home-network certificate from it; devices trust its root.
type CA struct {
	CertPEM []byte
	KeyPEM  []byte
}

// Root files written for Caddy, relative to the PKI directory.
const (
	rootCertFile = "root.crt"
	rootKeyFile  = "root.key"
)

// LoadOrCreateCA returns the CA kept in Hub state, creating it on first
// start. Concurrent first starts agree on a single CA.
func LoadOrCreateCA(ctx context.Context, db *pgxpool.Pool) (*CA, error) {
	ca, err := loadCA(ctx, db)
	if err == nil {
		return ca, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	fresh, err := newCA(time.Now())
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `INSERT INTO certificate_authority (cert_pem, key_pem)
		VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, string(fresh.CertPEM), string(fresh.KeyPEM)); err != nil {
		return nil, fmt.Errorf("router: storing CA: %w", err)
	}
	return loadCA(ctx, db)
}

func loadCA(ctx context.Context, db *pgxpool.Pool) (*CA, error) {
	var cert, key string
	err := db.QueryRow(ctx, `SELECT cert_pem, key_pem FROM certificate_authority`).Scan(&cert, &key)
	if err != nil {
		return nil, err
	}
	return &CA{CertPEM: []byte(cert), KeyPEM: []byte(key)}, nil
}

func newCA(now time.Time) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "OllinOne Hub Root CA", Organization: []string{"OllinOne Hub"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return &CA{
		CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		KeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

// WriteFiles writes the root certificate and key into dir, the PKI volume
// Caddy reads them from.
func (ca *CA) WriteFiles(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(dir, rootKeyFile), ca.KeyPEM, 0o600); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, rootCertFile), ca.CertPEM, 0o644)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Certificate parses the root certificate.
func (ca *CA) Certificate() (*x509.Certificate, error) {
	block, _ := pem.Decode(ca.CertPEM)
	if block == nil {
		return nil, errors.New("router: the CA certificate is not PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}
