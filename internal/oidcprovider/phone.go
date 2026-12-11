package oidcprovider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

// A Sister App signs in as one User for one App, through the authorization
// code flow in the phone's browser, as the public client
// PhoneClientID(appID), with no secret. Its request names the phone
// (device_name), and the Hub always asks the User before approving it.
// Trading the code registers the phone as a device.
//
// Its tokens are the App's tokens: they are stored with the App's id as
// their client, so the App's server can introspect the access tokens its
// Sister App presents. Each is bound to the device it was issued to, and
// disconnecting the device deletes them all.

// phonePrefix starts the client id of every Sister App. App ids are
// reverse-domain names, which never hold a colon.
const phonePrefix = "phone:"

// phoneReturnPath follows a Sister App's id, as a link scheme of its own,
// in the one address the Hub sends its Users back to.
const phoneReturnPath = ":/signed-in"

// appURLClaim is the claim of a phone's ID token that says where its App
// is.
const appURLClaim = "app_url"

// deviceNameParam is the parameter of a Sister App's authorization request
// that names the phone, and maxDeviceName its longest value in characters.
const (
	deviceNameParam = "device_name"
	maxDeviceName   = 100
)

// needsOfflineAccess tells a Sister App why its sign-in is refused without a
// refresh token.
const needsOfflineAccess = "a phone needs the offline_access scope to stay signed in"

// PhoneClientID is the client id the Sister App of appID signs in as.
func PhoneClientID(appID string) string { return phonePrefix + appID }

// HubURL is the Hub's address, which the Provider's issuer is under: its
// address under the Tunnel's domain, so the QR code gives phones an address
// that works anywhere.
func (p *Provider) HubURL() string { return *p.hubURL.Load() }

// appOfClient returns the App a client id belongs to, and whether it is
// the App's Sister App.
func appOfClient(clientID string) (appID string, phone bool) {
	if id, ok := strings.CutPrefix(clientID, phonePrefix); ok {
		return id, true
	}
	return clientID, false
}

type deviceNameKey struct{}

// keepDeviceName keeps the phone's name an authorization request gives for
// CreateAuthRequest: the library drops parameters it does not know.
func keepDeviceName(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == authorizePath {
			// The library parses the form again and reports what is wrong with it.
			_ = r.ParseForm()
			r = r.WithContext(context.WithValue(r.Context(), deviceNameKey{}, r.Form.Get(deviceNameParam)))
		}
		next.ServeHTTP(w, r)
	})
}

// checkPhoneRequest checks what the library does not of a Sister App's
// authorization request, and returns the phone's name.
func (s *storage) checkPhoneRequest(ctx context.Context, r *oidc.AuthRequest) (string, error) {
	client, err := s.GetClientByClientID(ctx, r.ClientID)
	if err != nil {
		return "", err
	}
	// The library compares addresses once unescaped, but would send the
	// User to the address as it was given.
	if r.RedirectURI != client.RedirectURIs()[0] {
		return "", oidc.ErrInvalidRequestRedirectURI().WithDescription("a Sister App's redirect_uri is %s", client.RedirectURIs()[0])
	}
	if !slices.Contains(r.Scopes, oidc.ScopeOfflineAccess) {
		return "", oidc.ErrInvalidScope().WithDescription(needsOfflineAccess)
	}
	given, _ := ctx.Value(deviceNameKey{}).(string)
	name := strings.TrimSpace(given)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxDeviceName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", oidc.ErrInvalidRequest().WithDescription("device_name must name the phone in 1 to %d characters", maxDeviceName)
	}
	return name, nil
}

// registerDevice registers the phone name, on which the User userID signed
// in to appID's Sister App, inside tx, so it exists only if its tokens do.
func registerDevice(ctx context.Context, tx pgx.Tx, appID string, userID int64, name string) (int64, error) {
	var id int64
	// Holding the User's row keeps a User Deletion from signing them out
	// everywhere without seeing this phone.
	err := tx.QueryRow(ctx, `INSERT INTO devices (user_id, app_id, name)
		SELECT u.id, a.id, $3 FROM users u, apps a
		WHERE u.id = $1 AND u.deleted_at IS NULL AND a.id = $2 AND a.state = 'installed' AND a.sister_app IS NOT NULL
		FOR SHARE OF u
		RETURNING id`, userID, appID, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, oidc.ErrInvalidGrant().WithDescription("the User or the App is gone")
	}
	return id, err
}

// SetUserinfoFromRequest adds to a phone's ID token, at sign-in and at every
// refresh, the address of its App. The QR code leaves it out on purpose: a
// forged one could name the real Hub and someone else's server, and the
// phone would hand that server its access token.
func (s *storage) SetUserinfoFromRequest(ctx context.Context, info *oidc.UserInfo, r op.IDTokenRequest, _ []string) error {
	appID, phone := appOfClient(r.GetClientID())
	if !phone {
		return nil
	}
	at, err := s.appURL(ctx, appID)
	if err != nil {
		return err
	}
	info.AppendClaims(appURLClaim, at)
	return nil
}

// phoneClient is an App's Sister App as op.Client: a public native client
// that may use only the authorization code flow (with PKCE) and refresh
// tokens.
type phoneClient struct {
	appID string
	// sisterID is the Sister App's id, the scheme of its return address.
	sisterID string
	loginURL string
}

var (
	_ op.Client                    = (*phoneClient)(nil)
	_ op.CanSetUserinfoFromRequest = (*storage)(nil)
)

func (c *phoneClient) GetID() string                       { return PhoneClientID(c.appID) }
func (c *phoneClient) RedirectURIs() []string              { return []string{c.sisterID + phoneReturnPath} }
func (c *phoneClient) PostLogoutRedirectURIs() []string    { return nil }
func (c *phoneClient) ApplicationType() op.ApplicationType { return op.ApplicationTypeNative }
func (c *phoneClient) AuthMethod() oidc.AuthMethod         { return oidc.AuthMethodNone }
func (c *phoneClient) ResponseTypes() []oidc.ResponseType {
	return []oidc.ResponseType{oidc.ResponseTypeCode}
}
func (c *phoneClient) GrantTypes() []oidc.GrantType {
	return []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken}
}
func (c *phoneClient) LoginURL(id string) string            { return c.loginURL + url.QueryEscape(id) }
func (c *phoneClient) AccessTokenType() op.AccessTokenType  { return op.AccessTokenTypeBearer }
func (c *phoneClient) IDTokenLifetime() time.Duration       { return idTokenLifetime }
func (c *phoneClient) DevMode() bool                        { return false }
func (c *phoneClient) IsScopeAllowed(string) bool           { return false }
func (c *phoneClient) IDTokenUserinfoClaimsAssertion() bool { return true }
func (c *phoneClient) ClockSkew() time.Duration             { return 0 }
func (c *phoneClient) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return allScopes
}
func (c *phoneClient) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return allScopes
}
