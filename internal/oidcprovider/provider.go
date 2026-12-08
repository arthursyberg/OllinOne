// Package oidcprovider is the Hub's OpenID Connect Provider, built on the
// zitadel/oidc library. Every installed App is one of its clients, so a
// User signed in at the Hub arrives at every App already signed in.
//
// The Provider serves discovery, authorization, token, userinfo,
// introspection, revocation, end-session and key endpoints under the
// issuer's path (/oidc). It supports only the authorization code flow with
// PKCE (S256), plus refresh tokens. It has no login page of its own: an
// authorization request sends the browser to the Hub's front end at
// /app-sign-in, which signs the User in if need be and then calls Approve
// through the Hub API.
//
// Clients are registered at install (Register) and belong to the App's
// installation: they go with the App's record, together with every token
// issued to them.
package oidcprovider

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/op"
	"golang.org/x/text/language"

	"github.com/arthursyberg/OllinOne/internal/identity"
)

// Path is where the Provider is served on the Hub; the issuer ends with it.
const Path = "/oidc"

// SignInPath is the Hub front-end page an authorization request sends the
// browser to, with ?request=<id>.
const SignInPath = "/app-sign-in"

const (
	authRequestLifetime  = 10 * time.Minute
	accessTokenLifetime  = 15 * time.Minute
	refreshTokenLifetime = 30 * 24 * time.Hour
	idTokenLifetime      = time.Hour
)

// ErrRequestInvalid means a sign-in request is unknown, expired or already
// used.
var ErrRequestInvalid = errors.New("this sign-in request has expired or was already used; open the App again")

// Users looks Users up for the claims the Provider issues.
type Users interface {
	UserByID(ctx context.Context, id int64) (identity.User, error)
}

// Credentials are what an App needs to sign Users in through the Hub.
type Credentials struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Provider is the Hub's OpenID Connect Provider.
type Provider struct {
	issuer  string
	hubURL  string
	store   *storage
	op      *op.Provider
	handler http.Handler
}

// New returns the Provider for the Hub served at hubURL (such as
// https://hub.home.arpa). Its issuer is hubURL + Path. It makes its signing
// and encryption keys on first start and keeps them in the Hub's database.
func New(ctx context.Context, db *pgxpool.Pool, users Users, hubURL string, log *slog.Logger) (*Provider, error) {
	u, err := url.Parse(hubURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("oidcprovider: the Hub's address %q is not https://<host>", hubURL)
	}
	hubURL = strings.TrimSuffix(hubURL, "/")
	keys, err := loadOrCreateKeys(ctx, db)
	if err != nil {
		return nil, err
	}
	p := &Provider{issuer: hubURL + Path, hubURL: hubURL}
	p.store = &storage{db: db, users: users, keys: keys, loginURL: hubURL + SignInPath + "?request="}
	cfg := &op.Config{
		CryptoKey:             keys.crypto,
		CodeMethodS256:        true,
		AuthMethodPost:        true,
		GrantTypeRefreshToken: true,
		SupportedUILocales:    []language.Tag{language.English},
		SupportedScopes:       []string{"openid", "profile", "offline_access"},
		SupportedClaims:       []string{"sub", "aud", "exp", "iat", "iss", "auth_time", "nonce", "azp", "at_hash", "name", "preferred_username"},
	}
	opts := []op.Option{}
	if log != nil {
		opts = append(opts, op.WithLogger(log.With("module", "oidc")))
	}
	p.op, err = op.NewProvider(cfg, p.store, op.StaticIssuer(p.issuer), opts...)
	if err != nil {
		return nil, fmt.Errorf("oidcprovider: %w", err)
	}
	p.handler = http.StripPrefix(Path, p.op)
	return p, nil
}

// Issuer is the Provider's issuer URL, which Apps discover it from.
func (p *Provider) Issuer() string { return p.issuer }

// ServeHTTP serves the Provider's endpoints, for requests under Path.
func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.handler.ServeHTTP(w, r) }

// Register makes appID a client of the Provider, allowed to send Users back
// to redirectURIs, and returns its credentials. The secret is shown only
// this once. Registering again replaces the client and its secret. The
// App's record must exist; the client goes when it does.
func (p *Provider) Register(ctx context.Context, appID string, redirectURIs []string) (Credentials, error) {
	if len(redirectURIs) == 0 {
		return Credentials{}, errors.New("oidcprovider: an App needs at least one redirect address")
	}
	for _, r := range redirectURIs {
		if u, err := url.Parse(r); err != nil || u.Scheme != "https" || u.Host == "" || u.Fragment != "" {
			return Credentials{}, fmt.Errorf("oidcprovider: redirect address %q is not an https URL", r)
		}
	}
	secret := newSecret()
	_, err := p.store.db.Exec(ctx, `INSERT INTO oidc_clients (id, app_id, secret_hash, redirect_uris)
		VALUES ($1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET secret_hash = EXCLUDED.secret_hash,
			redirect_uris = EXCLUDED.redirect_uris, created_at = now()`,
		appID, hash(secret), redirectURIs)
	if err != nil {
		return Credentials{}, fmt.Errorf("oidcprovider: registering %s: %w", appID, err)
	}
	return Credentials{Issuer: p.issuer, ClientID: appID, ClientSecret: secret}, nil
}

// Remove removes appID's client and every token issued to it. Removing an
// unknown client is not an error.
func (p *Provider) Remove(ctx context.Context, appID string) error {
	_, err := p.store.db.Exec(ctx, `DELETE FROM oidc_clients WHERE app_id = $1`, appID)
	return err
}

// Approve records that the sign-in request id is for u, who is signed in
// at the Hub, and returns the address to send their browser to next: the
// Provider's callback, which sends them on to the App with a code.
func (p *Provider) Approve(ctx context.Context, id string, u identity.User) (string, error) {
	tag, err := p.store.db.Exec(ctx, `UPDATE oidc_auth_requests SET user_id = $2, auth_time = now()
		WHERE id = $1 AND expires_at > now() AND code_hash IS NULL`, id, u.ID)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrRequestInvalid
	}
	return p.op.AuthorizationEndpoint().Absolute(p.issuer) + "/callback?id=" + url.QueryEscape(id), nil
}

func subject(userID int64) string { return strconv.FormatInt(userID, 10) }

func parseSubject(sub string) (int64, error) {
	id, err := strconv.ParseInt(sub, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("oidcprovider: bad subject %q", sub)
	}
	return id, nil
}

// newSecret returns a random 256-bit secret for clients and refresh tokens.
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// newID returns a random 128-bit id.
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// hash is how secrets, codes and refresh tokens are stored: they carry
// enough entropy that a plain SHA-256 cannot be brute-forced.
func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
