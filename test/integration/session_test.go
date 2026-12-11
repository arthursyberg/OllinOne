//go:build integration

package integration

import (
	"net/http"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// setUpFirstAdmin runs first-run setup and returns the Admin's password.
func setUpFirstAdmin(t *testing.T, hub *harness.Hub, username string) string {
	t.Helper()
	const password = "a long admin password"
	c := hub.SetupClient(t)
	r := c.Post("/api/v1/setup", map[string]string{"username": username, "password": password})
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("start setup: %s %s", r.Status, r.Body)
	}
	var started setupStarted
	r.JSON(t, &started)
	r = c.Post("/api/v1/setup/complete", map[string]string{
		"setupToken": started.SetupToken, "recoveryCode": started.RecoveryKit.RecoveryCode})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("finish setup: %s %s", r.Status, r.Body)
	}
	return password
}

func TestAdminSignsInAndOut(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	password := setUpFirstAdmin(t, hub, "ana")
	c := hub.Client(t)

	if r := c.Get("/api/v1/session"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session before sign in: %s", r.Status)
	}
	r := c.Post("/api/v1/session", map[string]string{"username": "ana", "password": "not the password"})
	if r.StatusCode != http.StatusUnauthorized || errorCode(t, r) != "bad_credentials" {
		t.Fatalf("sign in with a wrong password: %s %s", r.Status, r.Body)
	}
	r = c.Post("/api/v1/session", map[string]string{"username": "nobody", "password": password})
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sign in as an unknown user: %s %s", r.Status, r.Body)
	}

	r = c.Post("/api/v1/session", map[string]string{"username": "ana", "password": password})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("sign in: %s %s", r.Status, r.Body)
	}
	for _, ck := range r.Cookies() {
		if ck.Name == "ollinone_session" && (!ck.Secure || !ck.HttpOnly) {
			t.Fatalf("session cookie %+v must be Secure and HttpOnly", ck)
		}
	}
	var me sessionInfo
	c.Get("/api/v1/session").JSON(t, &me)
	if me.User.Username != "ana" || me.User.Role != "admin" {
		t.Fatalf("session = %+v, want Admin ana", me)
	}

	// Sessions live in Hub state, so they survive a Hub restart.
	hub.Restart(t, "hub")
	if r := c.Get("/api/v1/session"); r.StatusCode != http.StatusOK {
		t.Fatalf("session after Hub restart: %s", r.Status)
	}

	signedIn := c.Cookies()
	if r := c.Do(http.MethodDelete, "/api/v1/session", nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out: %s %s", r.Status, r.Body)
	}
	if r := c.Get("/api/v1/session"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session after sign out: %s", r.Status)
	}
	// The old session token is dead on the Hub, not just forgotten by the
	// browser.
	replay := hub.Client(t)
	replay.SetCookies(signedIn)
	if r := replay.Get("/api/v1/session"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed session after sign out: %s", r.Status)
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	password := setUpFirstAdmin(t, hub, "ana")
	c := hub.Client(t)
	r := c.DoWithHeaders(http.MethodPost, "/api/v1/session",
		map[string]string{"username": "ana", "password": password},
		http.Header{"Origin": {"https://evil.example"}})
	if r.StatusCode != http.StatusForbidden || errorCode(t, r) != "cross_origin" {
		t.Fatalf("cross-site sign in: %s %s", r.Status, r.Body)
	}
}

func TestFrontEndIsServedByTheHub(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	c := hub.Client(t)
	// Every screen's address opens the front end, which routes on the
	// client: the launcher, sign-in, the settings area and the people screens.
	for _, path := range []string{"/", "/sign-in", "/settings", "/settings/users", "/settings/restrictions",
		"/security", "/pairing/notes", "/join", "/reset-password", "/recovery-kit"} {
		r := c.Get(path)
		if r.StatusCode != http.StatusOK || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s: %s %s", path, r.Status, r.Header.Get("Content-Type"))
		}
		if !strings.Contains(string(r.Body), "<script") {
			t.Fatalf("GET %s did not return the front end: %s", path, r.Body)
		}
	}

	// The page and its stylesheets load everything from the Hub itself,
	// fonts and the scripts of screens fetched when they first open included:
	// nothing is fetched from another host.
	page := c.Get("/")
	assets := assetRefs(t, string(page.Body))
	var scripts, styles, fonts int
	seen := map[string]bool{}
	for len(assets) > 0 {
		path := assets[0]
		assets = assets[1:]
		if seen[path] {
			continue
		}
		seen[path] = true
		r := c.Get(path)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %s", path, r.Status)
		}
		if !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
			t.Errorf("GET %s: Cache-Control %q, want a hashed asset cached for good", path, r.Header.Get("Cache-Control"))
		}
		ct := r.Header.Get("Content-Type")
		switch {
		case strings.HasSuffix(path, ".js"):
			scripts++
			if !strings.HasPrefix(ct, "text/javascript") {
				t.Errorf("GET %s: Content-Type %q", path, ct)
			}
			assets = append(assets, scriptRefs(string(r.Body))...)
		case strings.HasSuffix(path, ".css"):
			styles++
			if !strings.HasPrefix(ct, "text/css") {
				t.Errorf("GET %s: Content-Type %q", path, ct)
			}
			assets = append(assets, cssRefs(t, path, string(r.Body))...)
		case strings.HasSuffix(path, ".woff2"):
			fonts++
			if ct != "font/woff2" {
				t.Errorf("GET %s: Content-Type %q, want font/woff2", path, ct)
			}
		case strings.HasSuffix(path, ".woff"):
			if ct != "font/woff" {
				t.Errorf("GET %s: Content-Type %q, want font/woff", path, ct)
			}
		}
	}
	if scripts < 2 || styles == 0 || fonts == 0 {
		t.Fatalf("the front end loads %d scripts, %d stylesheets and %d fonts, want each bundled, and screens in scripts of their own", scripts, styles, fonts)
	}

	if r := c.Get("/api/v1/no-such-endpoint"); r.StatusCode != http.StatusNotFound || errorCode(t, r) != "not_found" {
		t.Fatalf("unknown API endpoint: %s %s", r.Status, r.Body)
	}
}

var (
	htmlRef = regexp.MustCompile(`(?:src|href)="([^"]+)"`)
	cssRef  = regexp.MustCompile(`url\(\s*['"]?([^'")]+)['"]?\s*\)`)
	// The bundler writes the script of a screen as ./name-hash.js where it
	// is imported.
	scriptRef = regexp.MustCompile("[\"'`]\\./([\\w-]+\\.js)[\"'`]")
)

// assetRefs returns the Hub paths of the scripts and stylesheets a page
// loads, failing the test for any reference to another host.
func assetRefs(t *testing.T, page string) []string {
	t.Helper()
	var paths []string
	for _, m := range htmlRef.FindAllStringSubmatch(page, -1) {
		if strings.Contains(m[1], "//") {
			t.Errorf("the page loads %s from another host", m[1])
			continue
		}
		if strings.HasSuffix(m[1], ".js") || strings.HasSuffix(m[1], ".css") {
			paths = append(paths, m[1])
		}
	}
	return paths
}

// scriptRefs returns the Hub paths of the scripts a script loads.
func scriptRefs(script string) []string {
	var paths []string
	for _, m := range scriptRef.FindAllStringSubmatch(script, -1) {
		paths = append(paths, "/assets/"+m[1])
	}
	return paths
}

// cssRefs returns the Hub paths a stylesheet at cssPath loads, failing the
// test for any reference to another host.
func cssRefs(t *testing.T, cssPath, css string) []string {
	t.Helper()
	var paths []string
	for _, m := range cssRef.FindAllStringSubmatch(css, -1) {
		ref := m[1]
		switch {
		case strings.HasPrefix(ref, "data:"):
		case strings.Contains(ref, "//"):
			t.Errorf("%s loads %s from another host", cssPath, ref)
		case strings.HasPrefix(ref, "/"):
			paths = append(paths, ref)
		default:
			paths = append(paths, path.Join(path.Dir(cssPath), ref))
		}
	}
	return paths
}
