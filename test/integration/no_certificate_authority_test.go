//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// The Hub has no certificate authority (ADR 0012): no device is ever asked
// to trust one, so neither the guide to trusting it nor its root
// certificate is served, at the Core's own address or through the Tunnel.
// What is left at those paths is the front end, as at any unknown page.
func TestTheHubServesNoCertificateToTrust(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	for door, c := range map[string]*harness.Client{"the Core's address": hub.Home(t), "the Tunnel": hub.Client(t)} {
		home := c.Get("/")
		for _, path := range []string{"/trust", "/trust/ollinone-hub-root.crt"} {
			r := c.Get(path)
			if bytes.Contains(r.Body, []byte("BEGIN CERTIFICATE")) || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
				t.Fatalf("%s through %s serves %s %q", path, door, r.Header.Get("Content-Type"), r.Body)
			}
			if r.StatusCode == http.StatusOK && !bytes.Equal(r.Body, home.Body) {
				t.Fatalf("%s through %s serves a page of its own: %q", path, door, r.Body)
			}
		}
	}
}

// An App's server reaches the Hub's issuer inside the Core, over plain
// HTTP at the address it is handed, and nothing else of the Hub there. The
// document it discovers keeps the one issuer, and the pages a browser
// opens, at https://hub.<domain>, but sends the server's own calls to the
// Hub inside the Core.
func TestAnAppsServerDiscoversTheIssuerInsideTheCore(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	inside := "http://" + hub.HomeHost + ":8082"
	app := hub.Inside(t)

	var doc map[string]any
	r := app.DoURL(http.MethodGet, inside+"/oidc/.well-known/openid-configuration", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("discovery inside the Core: %s %s", r.Status, r.Body)
	}
	r.JSON(t, &doc)
	if doc["issuer"] != hub.URL+"/oidc" {
		t.Fatalf("issuer = %v, want %s/oidc", doc["issuer"], hub.URL)
	}
	for _, browser := range []string{"authorization_endpoint", "end_session_endpoint"} {
		if v, _ := doc[browser].(string); !strings.HasPrefix(v, hub.URL+"/oidc/") {
			t.Errorf("%s = %q, want it at the Hub's address", browser, v)
		}
	}
	for _, server := range []string{"token_endpoint", "userinfo_endpoint", "introspection_endpoint", "revocation_endpoint", "jwks_uri"} {
		v, _ := doc[server].(string)
		if !strings.HasPrefix(v, inside+"/oidc/") {
			t.Errorf("%s = %q, want it inside the Core at %s", server, v, inside)
			continue
		}
		if server == "jwks_uri" {
			if r := app.DoURL(http.MethodGet, v, nil); r.StatusCode != http.StatusOK || !bytes.Contains(r.Body, []byte(`"keys"`)) {
				t.Errorf("the keys inside the Core: %s %s", r.Status, r.Body)
			}
		}
	}

	for _, path := range []string{"/", "/api/v1/session", "/api/v1/setup"} {
		if r := app.DoURL(http.MethodGet, inside+path, nil); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s inside the Core: %s, want only the issuer served there", path, r.Status)
		}
	}
}
