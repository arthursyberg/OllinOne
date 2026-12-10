//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// follow sends GET rawURL and follows redirects, across the Hub and Apps,
// until an answer is not a redirect. It returns that answer and its URL.
func follow(t *testing.T, c *harness.Client, rawURL string) (*harness.Response, *url.URL) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		r := c.DoURL(http.MethodGet, u.String(), nil)
		if r.StatusCode < 300 || r.StatusCode >= 400 {
			return r, u
		}
		next, err := u.Parse(r.Header.Get("Location"))
		if err != nil {
			t.Fatalf("redirect from %s to %q: %v", u, r.Header.Get("Location"), err)
		}
		u = next
	}
	t.Fatalf("too many redirects, last at %s", u)
	return nil, nil
}

// openApp opens the fixture App's sign-in as a browser would and returns
// the sign-in request the Hub's sign-in page was opened for.
func openApp(t *testing.T, c *harness.Client) string {
	t.Helper()
	return openAppAt(t, c, harness.Domain)
}

// openAppAt is openApp for a Hub whose Tunnel is at domain.
func openAppAt(t *testing.T, c *harness.Client, domain string) string {
	t.Helper()
	r, at := follow(t, c, "https://notes."+domain+"/login")
	if r.StatusCode != http.StatusOK || at.Host != "hub."+domain || at.Path != "/app-sign-in" {
		t.Fatalf("opening the App's sign-in ended at %s with %s %s, want the Hub's sign-in page", at, r.Status, r.Body)
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("the Hub's sign-in page is not the front end: %s %s", r.Header.Get("Content-Type"), r.Body)
	}
	return at.Query().Get("request")
}

// continueToApp does what the Hub's sign-in page does once the User is
// signed in, then follows the browser back to the App, and returns who the
// App says is signed in.
func continueToApp(t *testing.T, c *harness.Client, request string) appUser {
	t.Helper()
	return continueToAppAt(t, c, harness.Domain, request)
}

// continueToAppAt is continueToApp for a Hub whose Tunnel is at domain.
func continueToAppAt(t *testing.T, c *harness.Client, domain, request string) appUser {
	t.Helper()
	r := c.Post("/api/v1/app-sign-in", map[string]string{"request": request})
	wantStatus(t, "continuing to the App", r, http.StatusOK)
	var next struct{ Redirect string }
	r.JSON(t, &next)
	r, at := follow(t, c, next.Redirect)
	if r.StatusCode != http.StatusOK || at.Host != "notes."+domain || at.Path != "/me" {
		t.Fatalf("going back to the App ended at %s with %s %s", at, r.Status, r.Body)
	}
	var who appUser
	r.JSON(t, &who)
	return who
}

type appUser struct {
	Subject          string
	Username         string
	UserinfoUsername string
	UserinfoError    string
}

func TestASignedInUserArrivesAtAnAppSignedIn(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	wantStatus(t, "install", install(admin, notesID), http.StatusCreated)

	// The Hub is an OpenID Connect Provider offering the code flow with
	// PKCE (S256) only.
	var discovery struct {
		Issuer                        string   `json:"issuer"`
		AuthorizationEndpoint         string   `json:"authorization_endpoint"`
		TokenEndpoint                 string   `json:"token_endpoint"`
		ResponseTypesSupported        []string `json:"response_types_supported"`
		CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	}
	r := admin.Get("/oidc/.well-known/openid-configuration")
	wantStatus(t, "discovery", r, http.StatusOK)
	r.JSON(t, &discovery)
	if discovery.Issuer != hub.URL+"/oidc" || !strings.HasPrefix(discovery.TokenEndpoint, hub.URL+"/oidc/") ||
		!strings.HasPrefix(discovery.AuthorizationEndpoint, hub.URL+"/oidc/") {
		t.Fatalf("discovery = %+v", discovery)
	}
	// (The library always lists the implicit response types in discovery;
	// every App's client refuses them, as checked below.)
	if strings.Join(discovery.CodeChallengeMethodsSupported, ",") != "S256" {
		t.Fatalf("discovery offers PKCE methods %v, want S256 only", discovery.CodeChallengeMethodsSupported)
	}

	// Signed in at the Hub, the Admin opens the App and arrives signed in,
	// with no form to fill in.
	request := openApp(t, admin)
	who := continueToApp(t, admin, request)
	if who.Username != "ana" || who.Subject == "" {
		t.Fatalf("the App sees %+v, want ana", who)
	}
	if who.UserinfoUsername != "ana" {
		t.Fatalf("the App's access token does not open the Hub's userinfo: %+v", who)
	}
	// A sign-in request works once.
	wantError(t, "reusing a sign-in request", admin.Post("/api/v1/app-sign-in", map[string]string{"request": request}),
		http.StatusNotFound, "sign_in_request_invalid")

	authorize := func(q url.Values) *harness.Response {
		return admin.Get("/oidc/authorize?" + q.Encode())
	}
	base := func() url.Values {
		return url.Values{"client_id": {notesID}, "redirect_uri": {notesURL + "/auth/callback"},
			"response_type": {"code"}, "scope": {"openid"}, "state": {"st"}}
	}
	// Without PKCE, or with the plain method, the App gets an error back.
	plain := base()
	plain.Set("code_challenge", "abc")
	plain.Set("code_challenge_method", "plain")
	// Nor is there any flow but the code flow.
	implicit := base()
	implicit.Set("response_type", "id_token token")
	implicit.Set("nonce", "n")
	implicit.Set("code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	implicit.Set("code_challenge_method", "S256")
	for what, q := range map[string]url.Values{"no PKCE": base(), "plain PKCE": plain, "the implicit flow": implicit} {
		r := authorize(q)
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc != nil && loc.Fragment != "" {
			loc.RawQuery = loc.Fragment
		}
		if r.StatusCode != http.StatusFound || loc == nil || loc.Host != "notes."+harness.Domain ||
			loc.Query().Get("error") == "" || loc.Query().Get("state") != "st" ||
			loc.Query().Get("code") != "" || loc.Query().Get("access_token") != "" {
			t.Fatalf("authorizing with %s: %s, Location %q", what, r.Status, r.Header.Get("Location"))
		}
	}
	// An address the App did not register is never redirected to.
	other := base()
	other.Set("redirect_uri", "https://evil.example/cb")
	other.Set("code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	other.Set("code_challenge_method", "S256")
	if r := authorize(other); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("authorizing to an unregistered address: %s, Location %q", r.Status, r.Header.Get("Location"))
	}
	// Nor does an App that is not installed get a sign-in.
	unknown := base()
	unknown.Set("client_id", "org.example.unknown")
	if r := authorize(unknown); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("authorizing an unknown App: %s, Location %q", r.Status, r.Header.Get("Location"))
	}
	// The token endpoint wants the App's secret.
	tr := hub.Client(t).DoWithHeaders(http.MethodPost, "/oidc/oauth/token", nil, http.Header{})
	if tr.StatusCode < 400 {
		t.Fatalf("token endpoint without credentials: %s %s", tr.Status, tr.Body)
	}
}

func TestAUserNotSignedInIsSentToTheHubAndBack(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	wantStatus(t, "install", install(admin, notesID), http.StatusCreated)
	const password = "bo's long password"
	invite(t, hub, admin, "bo", password)

	browser := hub.Client(t)
	if r := browser.DoURL(http.MethodGet, notesURL+"/me", nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App before signing in: %s %s", r.Status, r.Body)
	}
	request := openApp(t, browser)
	// The Hub's sign-in page finds nobody signed in and asks to sign in.
	wantError(t, "continuing before signing in", browser.Post("/api/v1/app-sign-in", map[string]string{"request": request}),
		http.StatusUnauthorized, "not_signed_in")
	// Someone else's browser cannot finish this sign-in, even signed in:
	// a link to the Hub's sign-in page handed to another User signs
	// nobody in.
	wantError(t, "finishing another browser's sign-in", admin.Post("/api/v1/app-sign-in", map[string]string{"request": request}),
		http.StatusNotFound, "sign_in_request_invalid")
	wantStatus(t, "sign in as bo", signIn(browser, map[string]string{"username": "bo", "password": password}), http.StatusOK)
	if who := continueToApp(t, browser, request); who.Username != "bo" || who.UserinfoUsername != "bo" {
		t.Fatalf("the App sees %+v, want bo", who)
	}
}
