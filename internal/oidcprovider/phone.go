package oidcprovider

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

// A Sister App signs in as one User for one App by Pairing, never through
// the authorization endpoint. Pairing hands it a refresh token
// (IssuePhoneToken); from then on it uses the Provider's token endpoint
// like any OAuth client, as the public client PhoneClientID(appID), with
// no secret.
//
// Its tokens are the App's tokens: they are stored with the App's id as
// their client, so the App's server can introspect the access tokens its
// Sister App presents. Each is bound to the device it was issued to, and
// disconnecting the device deletes them all.

// phonePrefix starts the client id of every Sister App. App ids are
// reverse-domain names, which never hold a colon.
const phonePrefix = "phone:"

// phoneScopes are what a Sister App's tokens carry: who the User is, and
// a refresh token so the phone stays connected.
var phoneScopes = []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeOfflineAccess}

// PhoneClientID is the client id the Sister App of appID uses at the token
// endpoint.
func PhoneClientID(appID string) string { return phonePrefix + appID }

// PhoneClientID is the client id the Sister App of appID uses at the token
// endpoint.
func (p *Provider) PhoneClientID(appID string) string { return PhoneClientID(appID) }

// HubURL is the Hub's address, which the Provider's issuer is under: its
// remote address while remote access is on, so Pairing hands phones an
// address that works away from home.
func (p *Provider) HubURL() string { return *p.hubURL.Load() }

// appOfClient returns the App a client id belongs to, and whether it is
// the App's Sister App.
func appOfClient(clientID string) (appID string, phone bool) {
	if id, ok := strings.CutPrefix(clientID, phonePrefix); ok {
		return id, true
	}
	return clientID, false
}

// IssuePhoneToken issues the first refresh token of a Sister App just
// paired as userID for appID on device deviceID, inside tx, so the token
// exists only if the Pairing does.
func (p *Provider) IssuePhoneToken(ctx context.Context, tx pgx.Tx, appID string, userID, deviceID int64) (string, error) {
	_, token, err := insertRefreshToken(ctx, tx, appID, userID, &deviceID, phoneScopes, []string{appID}, []string{}, time.Now())
	return token, err
}

// phoneClient is an App's Sister App as op.Client: a public native client
// that may only refresh tokens.
type phoneClient struct {
	appID string
}

var _ op.Client = (*phoneClient)(nil)

func (c *phoneClient) GetID() string                       { return PhoneClientID(c.appID) }
func (c *phoneClient) RedirectURIs() []string              { return nil }
func (c *phoneClient) PostLogoutRedirectURIs() []string    { return nil }
func (c *phoneClient) ApplicationType() op.ApplicationType { return op.ApplicationTypeNative }
func (c *phoneClient) AuthMethod() oidc.AuthMethod         { return oidc.AuthMethodNone }
func (c *phoneClient) ResponseTypes() []oidc.ResponseType  { return nil }
func (c *phoneClient) GrantTypes() []oidc.GrantType {
	return []oidc.GrantType{oidc.GrantTypeRefreshToken}
}
func (c *phoneClient) LoginURL(string) string               { return "" }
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
