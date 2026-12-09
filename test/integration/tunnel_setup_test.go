//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// tunnelSetup is first-run setup as GET /api/v1/setup shows it.
type tunnelSetup struct {
	Step        string
	Open        bool
	HomeNetwork bool
	Claimed     bool
	Domain      string
	HubURL      string
	Routes      []struct{ Hostname, Service string }
	Logs        []string
}

func setupAt(t *testing.T, c *harness.Client) tunnelSetup {
	t.Helper()
	r := c.Get("/api/v1/setup")
	wantStatus(t, "setup status", r, http.StatusOK)
	var st tunnelSetup
	r.JSON(t, &st)
	return st
}

func wantStep(t *testing.T, what string, c *harness.Client, step string) tunnelSetup {
	t.Helper()
	st := setupAt(t, c)
	if st.Step != step {
		t.Fatalf("%s: setup is at step %q, want %q (%+v)", what, st.Step, step, st)
	}
	return st
}

// setupLink asks the Core's address for the link that carries the browser
// over to the Hub's address, and returns its one-time token.
func setupLink(t *testing.T, hub *harness.Hub, home *harness.Client) string {
	t.Helper()
	r := home.Post("/api/v1/setup/verify", nil)
	wantStatus(t, "asking for the setup link", r, http.StatusOK)
	var link struct{ URL string }
	r.JSON(t, &link)
	u, err := url.Parse(link.URL)
	if err != nil || u.Scheme != "https" || u.Host != hub.Host || u.Path != "/setup" || u.Query().Get("token") == "" {
		t.Fatalf("the setup link is %q, want https://%s/setup?token=...", link.URL, hub.Host)
	}
	return u.Query().Get("token")
}

func claim(c *harness.Client, token string) *harness.Response {
	return c.Post("/api/v1/setup/claim", map[string]string{"token": token})
}

func TestAFreshHubIsSetUpThroughItsTunnel(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t, harness.WithoutTunnel(), harness.WithEnv("OLLINONE_SETUP_TOKEN_LIFETIME", "3s"))
	home := hub.Home(t).WithTimeout(time.Minute)
	edge := hub.Client(t)

	// A fresh Hub opens at the Core's own address, at the first step; the
	// Tunnel serves nothing yet.
	if st := wantStep(t, "a fresh Hub", home, "tunnel"); !st.Open || !st.HomeNetwork {
		t.Fatalf("a fresh Hub's setup = %+v", st)
	}
	if r := edge.Get("/api/v1/setup"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the Tunnel serves the Hub before it is set up: %s", r.Status)
	}

	// What is not a token is refused; a token that never connects saves
	// nothing, and shows cloudflared's own words.
	wantError(t, "pasting an API token", home.Post("/api/v1/setup/tunnel", map[string]string{"token": "pZr9JY8gq4Hk3nVQ2bLx7mTt0aWc5dEf1uRi6sOy"}),
		http.StatusBadRequest, "bad_token")
	r := home.Post("/api/v1/setup/tunnel", map[string]string{"token": "cloudflared service install " + harness.TunnelToken("refused")})
	wantError(t, "a token Cloudflare refuses", r, http.StatusBadGateway, "tunnel_not_connected")
	var failed tunnelSetup
	r.JSON(t, &failed)
	if !strings.Contains(strings.Join(failed.Logs, "\n"), "Unauthorized") {
		t.Fatalf("the failed check shows logs %q, want cloudflared's reason", failed.Logs)
	}
	wantStep(t, "after a token that did not connect", home, "tunnel")
	wantError(t, "a domain before the token", home.Post("/api/v1/setup/domain", map[string]string{"domain": harness.Domain}),
		http.StatusConflict, "wrong_step")

	// The token from the dashboard's install command connects.
	r = home.Post("/api/v1/setup/tunnel", map[string]string{"token": "sudo cloudflared service install " + harness.TunnelToken("s3cret")})
	wantStatus(t, "pasting the tunnel token", r, http.StatusOK)
	wantStep(t, "after the token", home, "domain")

	// Setup resumes where it was after a restart.
	hub.Restart(t, "hub")
	wantStep(t, "after a restart", home, "domain")

	// The domain is tidied and checked; the routes to add are shown.
	wantError(t, "a home domain", home.Post("/api/v1/setup/domain", map[string]string{"domain": "hub.home.arpa"}),
		http.StatusBadRequest, "bad_domain")
	r = home.Post("/api/v1/setup/domain", map[string]string{"domain": " https://" + strings.ToUpper(harness.Domain) + "/ "})
	wantStatus(t, "typing the domain", r, http.StatusOK)
	st := wantStep(t, "after the domain", home, "verify")
	if st.Domain != harness.Domain || st.HubURL != hub.URL || len(st.Routes) != 2 ||
		st.Routes[0].Hostname != "hub."+harness.Domain || st.Routes[1].Hostname != "*."+harness.Domain ||
		st.Routes[0].Service != "http://caddy:8081" || st.Routes[1].Service != "http://caddy:8081" {
		t.Fatalf("setup after the domain = %+v", st)
	}

	// Nobody can create the first Admin before arriving through the
	// Tunnel with the setup link: not at home, not through the Tunnel.
	first := map[string]string{"username": "ana", "password": "correct horse battery"}
	wantError(t, "creating the first Admin at the Core's address", home.Post("/api/v1/setup", first), http.StatusForbidden, "not_through_tunnel")
	wantError(t, "creating the first Admin without the setup link", edge.Post("/api/v1/setup", first), http.StatusForbidden, "setup_not_claimed")

	// The setup link works only through the Tunnel, once, and not late.
	token := setupLink(t, hub, home)
	wantError(t, "the setup link at the Core's address", claim(home, token), http.StatusForbidden, "not_through_tunnel")
	wantError(t, "a made-up setup token", claim(edge, "not-the-token"), http.StatusGone, "setup_token_invalid")
	time.Sleep(4 * time.Second)
	wantError(t, "an expired setup token", claim(edge, token), http.StatusGone, "setup_token_invalid")
	wantStep(t, "before arriving through the Tunnel", home, "verify")
	token = setupLink(t, hub, home)
	wantStatus(t, "arriving through the Tunnel", claim(edge, token), http.StatusOK)
	wantError(t, "a used setup token", claim(hub.Client(t), token), http.StatusGone, "setup_token_invalid")
	if st := wantStep(t, "after arriving", edge, "admin"); !st.Claimed || st.HomeNetwork {
		t.Fatalf("setup through the Tunnel = %+v", st)
	}
	if st := setupAt(t, hub.Client(t)); st.Claimed {
		t.Fatal("another browser holds the setup claim")
	}

	// A restart keeps the step and the browser's claim.
	hub.Restart(t, "hub")
	wantStep(t, "after a restart", home, "admin")
	r = edge.Post("/api/v1/setup", first)
	wantStatus(t, "creating the first Admin through the Tunnel", r, http.StatusCreated)
	var started setupStarted
	r.JSON(t, &started)
	if len(started.RecoveryKit.RecoveryCode) < 20 {
		t.Fatalf("no Recovery Kit: %s", r.Body)
	}
	wantStatus(t, "finishing setup", edge.Post("/api/v1/setup/complete", map[string]string{
		"setupToken": started.SetupToken, "recoveryCode": started.RecoveryKit.RecoveryCode}), http.StatusOK)
	var me sessionInfo
	edge.Get("/api/v1/session").JSON(t, &me)
	if me.User.Username != "ana" || me.User.Role != "admin" {
		t.Fatalf("after setup, session = %+v", me)
	}
	wantStep(t, "after setup", edge, "done")

	// The Core's address no longer serves setup: it sends browsers to the
	// Hub's address.
	for _, path := range []string{"/", "/api/v1/setup"} {
		r := home.Get(path)
		if r.StatusCode != http.StatusPermanentRedirect || r.Header.Get("Location") != hub.URL+path {
			t.Fatalf("GET %s at the Core's address after setup: %s, Location %q", path, r.Status, r.Header.Get("Location"))
		}
	}
	if r := home.Post("/api/v1/setup/tunnel", map[string]string{"token": harness.TunnelToken("other")}); r.StatusCode < 300 || r.StatusCode >= 400 && r.StatusCode != http.StatusNotFound {
		t.Fatalf("pasting a token at the Core's address after setup: %s %s", r.Status, r.Body)
	}
}

func TestSetupAtTheCoreAddressIsOnlyForTheHomeNetwork(t *testing.T) {
	t.Parallel()
	// Count only a documentation range as home, so this test's own
	// address (Docker's bridge gateway, a private address) is outside it.
	hub := harness.Start(t, harness.WithoutTunnel(), harness.WithEnv("OLLINONE_HOME_NETWORKS", "192.0.2.0/24"))
	home := hub.Home(t)
	if st := wantStep(t, "from outside", home, "tunnel"); st.HomeNetwork {
		t.Fatalf("setup from outside = %+v", st)
	}
	token := map[string]string{"token": harness.TunnelToken("s3cret")}
	wantError(t, "pasting a token from outside", home.Post("/api/v1/setup/tunnel", token), http.StatusForbidden, "not_home_network")
	// A client cannot claim a home address.
	r := home.DoWithHeaders(http.MethodPost, "/api/v1/setup/tunnel", token, http.Header{"X-Forwarded-For": {"192.0.2.10"}})
	wantError(t, "pasting a token with a spoofed X-Forwarded-For", r, http.StatusForbidden, "not_home_network")
	wantStep(t, "after refusals", home, "tunnel")
}
