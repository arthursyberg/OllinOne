//go:build integration

package integration

import (
	"net/http"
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
	for _, path := range []string{"/", "/sign-in"} {
		r := c.Get(path)
		if r.StatusCode != http.StatusOK || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s: %s %s", path, r.Status, r.Header.Get("Content-Type"))
		}
		if !strings.Contains(string(r.Body), "<script") {
			t.Fatalf("GET %s did not return the front end: %s", path, r.Body)
		}
	}
	if r := c.Get("/api/v1/no-such-endpoint"); r.StatusCode != http.StatusNotFound || errorCode(t, r) != "not_found" {
		t.Fatalf("unknown API endpoint: %s %s", r.Status, r.Body)
	}
}
