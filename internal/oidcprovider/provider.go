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
//
// The Provider enforces Restrictions: a User restricted out of an App is
// refused at Approve, before reaching the App, and from the moment an
// Admin restricts them out, tokens the App already holds for them stop
// working (no new tokens, no refresh, no userinfo or introspection).
//
// An App's Sister App is a second, public client of the same App, which
// may only refresh tokens; Pairing gives it its first one (see phone.go).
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

	"github.com/jackc/pgx/v5"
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

// ErrNotAllowed means the User is restricted out of the App they are
// signing in to.
var ErrNotAllowed = errors.New("an Admin has not given you access to this App")

// Users looks Users up for the claims the Provider issues.
type Users interface {
	UserByID(ctx context.Context, id int64) (identity.User, error)
}

// Restrictions say whether a User may open an App (see
// internal/restrictions). An App's client id is its App id.
type Restrictions interface {
	Allowed(ctx context.Context, appID string, userID int64) (bool, error)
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
func New(ctx context.Context, db *pgxpool.Pool, users Users, restrictions Restrictions, hubURL string, log *slog.Logger) (*Provider, error) {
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
	p.store = &storage{db: db, users: users, restrictions: restrictions, keys: keys, loginURL: hubURL + SignInPath + "?request="}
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
	p.handler = http.StripPrefix(Path, p.bindBrowser(p.op))
	return p, nil
}

// BindingCookie names the cookie that ties sign-in request id to the
// browser that started it. Its path is the API endpoint that approves.
func BindingCookie(id string) string { return "ollinone_app_sign_in_" + id }

// BindingCookiePath is the only path the binding cookie is sent to.
const BindingCookiePath = "/api/v1/app-sign-in"

// bindBrowser gives the browser that starts a sign-in a cookie with a
// secret only it holds, and stores the secret's hash with the request.
// Approve asks for it back.
func (p *Provider) bindBrowser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/authorize" {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(&bindingWriter{ResponseWriter: w, r: r, p: p}, r)
	})
}

type bindingWriter struct {
	http.ResponseWriter
	r    *http.Request
	p    *Provider
	done bool
}

func (b *bindingWriter) WriteHeader(status int) {
	if !b.done {
		b.done = true
		b.bind(status)
	}
	b.ResponseWriter.WriteHeader(status)
}

func (b *bindingWriter) Write(data []byte) (int, error) {
	if !b.done {
		b.WriteHeader(http.StatusOK)
	}
	return b.ResponseWriter.Write(data)
}

// bind runs as the authorization endpoint answers. When it sends the
// browser to the sign-in page, the request gets its binding; if that
// fails the browser is sent nowhere.
func (b *bindingWriter) bind(status int) {
	loc := b.Header().Get("Location")
	prefix := b.p.store.loginURL
	if status != http.StatusFound || !strings.HasPrefix(loc, prefix) {
		return
	}
	id, err := url.QueryUnescape(strings.TrimPrefix(loc, prefix))
	if err != nil {
		return
	}
	secret := newSecret()
	tag, err := b.p.store.db.Exec(b.r.Context(), `UPDATE oidc_auth_requests SET browser_hash = $2
		WHERE id = $1 AND browser_hash IS NULL`, id, hash(secret))
	if err != nil || tag.RowsAffected() != 1 {
		b.Header().Del("Location")
		return
	}
	http.SetCookie(b.ResponseWriter, &http.Cookie{
		Name:     BindingCookie(id),
		Value:    secret,
		Path:     BindingCookiePath,
		MaxAge:   int(authRequestLifetime.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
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
	_, err := p.store.db.Exec(ctx, `INSERT INTO oidc_clients (id, secret_hash, redirect_uris)
		VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET secret_hash = EXCLUDED.secret_hash,
			redirect_uris = EXCLUDED.redirect_uris, created_at = now()`,
		appID, hash(secret), redirectURIs)
	if err != nil {
		return Credentials{}, fmt.Errorf("oidcprovider: registering %s: %w", appID, err)
	}
	return Credentials{Issuer: p.issuer, ClientID: appID, ClientSecret: secret}, nil
}

// Unregister removes appID's client and every token issued to it.
// Unregistering an unknown client is not an error.
func (p *Provider) Unregister(ctx context.Context, appID string) error {
	_, err := p.store.db.Exec(ctx, `DELETE FROM oidc_clients WHERE id = $1`, appID)
	return err
}

// Approve records that the sign-in request id is for u, who is signed in
// at the Hub, and returns the address to send their browser to next: the
// Provider's callback, which sends them on to the App with a code.
// binding is the value of the browser's BindingCookie(id): only the
// browser that started the sign-in may approve it, so a link to the
// sign-in page passed to someone else signs nobody in for the sender.
// A User restricted out of the App gets ErrNotAllowed.
func (p *Provider) Approve(ctx context.Context, id, binding string, u identity.User) (string, error) {
	if binding == "" {
		return "", ErrRequestInvalid
	}
	var clientID string
	err := p.store.db.QueryRow(ctx, `SELECT client_id FROM oidc_auth_requests
		WHERE id = $1 AND browser_hash = $2 AND expires_at > now() AND user_id IS NULL`, id, hash(binding)).Scan(&clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrRequestInvalid
	}
	if err != nil {
		return "", err
	}
	if err := p.store.checkAllowed(ctx, clientID, u.ID); err != nil {
		return "", err
	}
	tag, err := p.store.db.Exec(ctx, `UPDATE oidc_auth_requests SET user_id = $2, auth_time = now()
		WHERE id = $1 AND browser_hash = $3 AND expires_at > now() AND user_id IS NULL`, id, u.ID, hash(binding))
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

// newSecret returns a random 256-bit secret for clients, refresh tokens
// and browser bindings.
func newSecret() string { return randomString(32) }

// newID returns a random 128-bit id.
func newID() string { return randomString(16) }

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails: crypto/rand panics itself on failure
	return base64.RawURLEncoding.EncodeToString(b)
}

// hash is how secrets, codes and refresh tokens are stored: they carry
// enough entropy that a plain SHA-256 cannot be brute-forced.
func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
