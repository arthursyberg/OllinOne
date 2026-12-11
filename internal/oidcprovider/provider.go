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
// An App's Sister App is a second, public client of the same App: a phone
// signs in through the same flow, but only once the User has agreed to it
// on the Hub's page (see phone.go).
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
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/oidc"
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

// ErrNotConfirmed means a phone's sign-in was approved without saying that
// the User agreed to it.
var ErrNotConfirmed = errors.New("the Hub signs a phone in only when you agree to it")

// ErrOtherUser means the User who agreed to a phone's sign-in is not the one
// the browser is signed in as now.
var ErrOtherUser = errors.New("someone else is signed in to the Hub in this browser now")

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
	// Allowed asks through db: the pool or a transaction.
	Allowed(ctx context.Context, db queryRower, appID string, userID int64) (bool, error)
}

// AppURL returns the address an installed App is served at.
type AppURL func(ctx context.Context, appID string) (string, error)

// Credentials are what an App needs to sign Users in through the Hub.
type Credentials struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Provider is the Hub's OpenID Connect Provider.
type Provider struct {
	// hubURL is the Hub's address, such as https://hub.example.com. It
	// changes when first-run setup sets the Tunnel's domain (SetHubURL).
	hubURL atomic.Pointer[string]
	// internalURL is the Hub's address inside the Core, where Apps'
	// servers call the Provider over plain HTTP (see ServeInternal).
	internalURL string
	store       *storage
	op          *op.Provider
	handler     http.Handler
}

// New returns the Provider for the Hub served at hubURL (such as
// https://hub.example.com) and, inside the Core, at internalURL (such as
// http://hub.home.arpa:8082). Its issuer is hubURL + Path. appURL tells
// phones where their App is. It makes its
// signing and encryption keys on first start and keeps them in the Hub's
// database.
func New(ctx context.Context, db *pgxpool.Pool, users Users, restrictions Restrictions, appURL AppURL, hubURL, internalURL string, log *slog.Logger) (*Provider, error) {
	p := &Provider{internalURL: strings.TrimSuffix(internalURL, "/")}
	if err := p.SetHubURL(hubURL); err != nil {
		return nil, err
	}
	keys, err := loadOrCreateKeys(ctx, db)
	if err != nil {
		return nil, err
	}
	p.store = &storage{db: db, users: users, restrictions: restrictions, appURL: appURL, keys: keys, loginURL: p.loginURL}
	cfg := &op.Config{
		CryptoKey:             keys.crypto,
		CodeMethodS256:        true,
		AuthMethodPost:        true,
		GrantTypeRefreshToken: true,
		SupportedUILocales:    []language.Tag{language.English},
		SupportedScopes:       []string{"openid", "profile", "offline_access"},
		SupportedClaims:       []string{"sub", "aud", "exp", "iat", "iss", "auth_time", "nonce", "azp", "at_hash", "name", "preferred_username", appURLClaim},
	}
	opts := []op.Option{}
	if log != nil {
		opts = append(opts, op.WithLogger(log.With("module", "oidc")))
	}
	// One issuer at a time, not one per request's host: an App knows
	// the Hub by one issuer, the one it was handed.
	issuer := func(bool) (op.IssuerFromRequest, error) {
		return func(*http.Request) string { return p.Issuer() }, nil
	}
	p.op, err = op.NewProvider(cfg, p.store, issuer, opts...)
	if err != nil {
		return nil, fmt.Errorf("oidcprovider: %w", err)
	}
	p.handler = http.StripPrefix(Path, p.bindBrowser(keepDeviceName(p.op)))
	return p, nil
}

// BindingCookie names the cookie that ties sign-in request id to the
// browser that started it. Its path is the API endpoint that approves.
func BindingCookie(id string) string { return "ollinone_app_sign_in_" + id }

// BindingCookiePath is the only path, with those under it, the binding
// cookie is sent to.
const BindingCookiePath = "/api/v1/app-sign-in"

// authorizePath is the library's authorization endpoint, under Path.
const authorizePath = "/authorize"

// bindBrowser gives the browser that starts a sign-in a cookie with a
// secret only it holds, and stores the secret's hash with the request.
// Approve and PurposeOf ask for it back.
func (p *Provider) bindBrowser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != authorizePath {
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
	prefix := b.p.loginURL()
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

// Issuer is the Provider's issuer URL, which Apps discover it from: the
// Hub's address plus Path.
func (p *Provider) Issuer() string { return *p.hubURL.Load() + Path }

// SetHubURL changes the address the Hub is served at, and with it the
// issuer, as the Tunnel's domain is set (the Hub's address under the
// Admin's domain). Apps must be handed the new issuer; tokens issued under
// the old one stop being accepted by them.
func (p *Provider) SetHubURL(hubURL string) error {
	u, err := url.Parse(hubURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("oidcprovider: the Hub's address %q is not https://<host>", hubURL)
	}
	hubURL = strings.TrimSuffix(hubURL, "/")
	p.hubURL.Store(&hubURL)
	return nil
}

// RevokeAll ends every sign-in request, access token and refresh token
// the Provider has issued, Sister Apps' included, in tx, as when the issuer moves:
// every App and Sister App must sign its Users in again.
func (p *Provider) RevokeAll(ctx context.Context, tx pgx.Tx) error {
	for _, table := range []string{"oidc_access_tokens", "oidc_refresh_tokens", "oidc_auth_requests"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table); err != nil {
			return fmt.Errorf("oidcprovider: %w", err)
		}
	}
	return nil
}

// loginURL is where an authorization request sends the browser, followed
// by the request's id.
func (p *Provider) loginURL() string { return *p.hubURL.Load() + SignInPath + "?request=" }

// ServeHTTP serves the Provider's endpoints, for requests under Path.
func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.handler.ServeHTTP(w, r) }

// InternalDiscoveryURL is where Apps' servers discover the Provider
// inside the Core: its discovery document at the internal address.
func (p *Provider) InternalDiscoveryURL() string {
	return p.internalURL + Path + oidc.DiscoveryEndpoint
}

// ServeInternal serves the Provider's endpoints to Apps' servers inside
// the Core, for requests under Path. Its discovery document keeps the one
// issuer, and the endpoints a browser opens (authorization, end session),
// at the Hub's address, but names the endpoints a server calls (token,
// userinfo, introspection, revocation, keys) at the internal address, so
// Apps' servers never leave the Core nor need a certificate.
func (p *Provider) ServeInternal(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path+oidc.DiscoveryEndpoint || r.Method != http.MethodGet {
		p.ServeHTTP(w, r)
		return
	}
	public, internal := p.Issuer(), p.internalURL+Path
	cfg := op.CreateDiscoveryConfig(op.ContextWithIssuer(r.Context(), public), p.op, p.store)
	for _, endpoint := range []*string{&cfg.TokenEndpoint, &cfg.UserinfoEndpoint, &cfg.IntrospectionEndpoint, &cfg.RevocationEndpoint, &cfg.JwksURI} {
		if rest, ok := strings.CutPrefix(*endpoint, public); ok {
			*endpoint = internal + rest
		}
	}
	op.Discover(w, cfg)
}

// Register makes appID a client of the Provider, allowed to send Users back
// to redirectURIs, and returns its credentials. The secret is shown only
// this once. Registering again replaces the client and its secret. The
// App's record must exist; the client goes when it does.
func (p *Provider) Register(ctx context.Context, appID string, redirectURIs []string) (Credentials, error) {
	if err := checkRedirectURIs(redirectURIs); err != nil {
		return Credentials{}, err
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
	return Credentials{Issuer: p.Issuer(), ClientID: appID, ClientSecret: secret}, nil
}

// SetRedirectURIs changes where appID's client may send Users back to,
// keeping its secret, as the App's addresses change with the Tunnel's domain.
func (p *Provider) SetRedirectURIs(ctx context.Context, appID string, redirectURIs []string) error {
	if err := checkRedirectURIs(redirectURIs); err != nil {
		return err
	}
	tag, err := p.store.db.Exec(ctx, `UPDATE oidc_clients SET redirect_uris = $2 WHERE id = $1`, appID, redirectURIs)
	if err != nil {
		return fmt.Errorf("oidcprovider: updating %s: %w", appID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("oidcprovider: %s is not a client", appID)
	}
	return nil
}

// RedirectURIs returns where appID's client may send Users back to.
func (p *Provider) RedirectURIs(ctx context.Context, appID string) ([]string, error) {
	var uris []string
	err := p.store.db.QueryRow(ctx, `SELECT redirect_uris FROM oidc_clients WHERE id = $1`, appID).Scan(&uris)
	if err != nil {
		return nil, fmt.Errorf("oidcprovider: reading %s: %w", appID, err)
	}
	return uris, nil
}

func checkRedirectURIs(redirectURIs []string) error {
	if len(redirectURIs) == 0 {
		return errors.New("oidcprovider: an App needs at least one redirect address")
	}
	for _, r := range redirectURIs {
		if u, err := url.Parse(r); err != nil || u.Scheme != "https" || u.Host == "" || u.Fragment != "" {
			return fmt.Errorf("oidcprovider: redirect address %q is not an https URL", r)
		}
	}
	return nil
}

// Unregister removes appID's client and every token issued to it.
// Unregistering an unknown client is not an error.
func (p *Provider) Unregister(ctx context.Context, appID string) error {
	_, err := p.store.db.Exec(ctx, `DELETE FROM oidc_clients WHERE id = $1`, appID)
	return err
}

// SignInPurpose is what a waiting sign-in request is for, for the Hub's
// sign-in page to say.
type SignInPurpose struct {
	AppID   string
	AppName string
	// Phone is whether the App's Sister App asks, on the phone DeviceName:
	// the User must then agree before Approve.
	Phone      bool
	DeviceName string
	// Cancel is the address that takes a phone's User back to the Sister
	// App not signed in, if they do not agree.
	Cancel string
}

// PurposeOf returns what the sign-in request id is for. binding is the value
// of the browser's BindingCookie(id), as for Approve: only the browser that
// started the sign-in may ask.
func (p *Provider) PurposeOf(ctx context.Context, id, binding string) (SignInPurpose, error) {
	a, err := p.store.findWaiting(ctx, id, binding)
	if err != nil {
		return SignInPurpose{}, err
	}
	in := SignInPurpose{AppID: a.appID, AppName: a.appName, Phone: a.phone()}
	if !in.Phone {
		return in, nil
	}
	in.DeviceName = *a.deviceName
	denied := oidc.ErrAccessDenied()
	denied.State = a.state
	in.Cancel, err = op.AuthResponseURL(a.redirectURI, a.GetResponseType(), a.GetResponseMode(), denied, p.op.Encoder())
	return in, err
}

// Approve records that the sign-in request id is for u, who is signed in
// at the Hub, and returns the address to send their browser to next: for an
// App the Provider's callback, which sends them on to the App with a code;
// for a phone the Sister App's return address itself, with its code, so the
// Hub's page can also offer it as a link where the browser does not open an
// app by itself.
//
// binding is the value of the browser's BindingCookie(id): only the
// browser that started the sign-in may approve it, so a link to the
// sign-in page passed to someone else signs nobody in for the sender.
//
// A phone's User is asked first. confirmed says they agreed, else it gets
// ErrNotConfirmed; agreedAs is the username the question named, which gets
// ErrOtherUser unless it is u's, as another tab may have signed someone else
// in since. Either leaves the request open. An App's own sign-in needs
// neither. A User restricted out of the App gets ErrNotAllowed.
func (p *Provider) Approve(ctx context.Context, id, binding string, u identity.User, confirmed bool, agreedAs string) (string, error) {
	a, err := p.store.findWaiting(ctx, id, binding)
	if err != nil {
		return "", err
	}
	if a.phone() && !confirmed {
		return "", ErrNotConfirmed
	}
	if a.phone() && agreedAs != u.Username {
		return "", ErrOtherUser
	}
	if err := p.store.checkAllowed(ctx, p.store.db, a.appID, u.ID); err != nil {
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
	if a.phone() {
		approved, err := p.store.AuthRequestByID(ctx, id)
		if err != nil {
			return "", err
		}
		return op.BuildAuthResponseCallbackURL(ctx, approved, p.op)
	}
	return p.op.AuthorizationEndpoint().Absolute(p.Issuer()) + "/callback?id=" + url.QueryEscape(id), nil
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
