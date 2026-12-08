package oidcprovider

import (
	"crypto/subtle"
	"net/url"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

// client is an installed App as op.Client: a confidential web client that
// may use only the authorization code flow (with PKCE) and refresh tokens.
type client struct {
	id           string
	redirectURIs []string
	loginURL     string
}

var _ op.Client = (*client)(nil)

func (c *client) GetID() string                       { return c.id }
func (c *client) RedirectURIs() []string              { return c.redirectURIs }
func (c *client) ApplicationType() op.ApplicationType { return op.ApplicationTypeWeb }
func (c *client) AuthMethod() oidc.AuthMethod         { return oidc.AuthMethodBasic }
func (c *client) ResponseTypes() []oidc.ResponseType {
	return []oidc.ResponseType{oidc.ResponseTypeCode}
}
func (c *client) GrantTypes() []oidc.GrantType {
	return []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken}
}
func (c *client) LoginURL(id string) string                                    { return c.loginURL + url.QueryEscape(id) }
func (c *client) AccessTokenType() op.AccessTokenType                          { return op.AccessTokenTypeBearer }
func (c *client) IDTokenLifetime() time.Duration                               { return idTokenLifetime }
func (c *client) DevMode() bool                                                { return false }
func (c *client) RestrictAdditionalIdTokenScopes() func([]string) []string     { return allScopes }
func (c *client) RestrictAdditionalAccessTokenScopes() func([]string) []string { return allScopes }

// allScopes keeps every scope: clients get only the standard ones anyway.
func allScopes(s []string) []string          { return s }
func (c *client) IsScopeAllowed(string) bool { return false }

// IDTokenUserinfoClaimsAssertion puts the profile claims (the username)
// into the ID token, so an App need not call the userinfo endpoint.
func (c *client) IDTokenUserinfoClaimsAssertion() bool { return true }
func (c *client) ClockSkew() time.Duration             { return 0 }

// PostLogoutRedirectURIs are the App's own address: after signing out
// through the Hub, a User may be sent back to the App.
func (c *client) PostLogoutRedirectURIs() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range c.redirectURIs {
		u, err := url.Parse(r)
		if err != nil {
			continue
		}
		root := u.Scheme + "://" + u.Host + "/"
		if !seen[root] {
			seen[root] = true
			out = append(out, root)
		}
	}
	return out
}

func equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }
