//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// repairAfter is how long the Tunnel must be down before Tunnel Repair
// opens, shortened for tests.
const repairAfter = 3 * time.Second

func startForRepair(t *testing.T, opts ...harness.Option) *harness.Hub {
	t.Helper()
	return harness.Start(t, append([]harness.Option{
		harness.WithEnv("OLLINONE_TUNNEL_REPAIR_AFTER", repairAfter.String()),
		harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s"),
	}, opts...)...)
}

// takeTunnelDown cuts the Tunnel off from Cloudflare, as a revoked token
// or a deleted tunnel would: cloudflared stays, but never answers ready.
// It sets up a condition; it changes nothing the Hub is told.
func takeTunnelDown(t *testing.T, hub *harness.Hub) {
	t.Helper()
	if out, err := exec.Command("docker", "pause", hub.Project()+"-cloudflared").CombinedOutput(); err != nil {
		t.Fatalf("taking the Tunnel down: %v\n%s", err, out)
	}
}

type tunnelRepair struct {
	Open   bool
	Domain string
	HubURL string
	Change *tunnelChange
}

func repairStatus(t *testing.T, home *harness.Client) tunnelRepair {
	t.Helper()
	r := home.Get("/api/v1/tunnel-repair")
	wantStatus(t, "Tunnel Repair's status", r, http.StatusOK)
	var st tunnelRepair
	r.JSON(t, &st)
	return st
}

// waitRepairOpen waits until Tunnel Repair opens at the Core's address.
func waitRepairOpen(t *testing.T, home *harness.Client) tunnelRepair {
	t.Helper()
	deadline := time.Now().Add(repairAfter + 30*time.Second)
	for time.Now().Before(deadline) {
		if st := repairStatus(t, home); st.Open {
			return st
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("Tunnel Repair did not open with the Tunnel down")
	return tunnelRepair{}
}

func repair(home *harness.Client, code, token, domain string) *harness.Response {
	return home.Post("/api/v1/tunnel-repair", map[string]string{"recoveryCode": code, "token": token, "domain": domain})
}

func hasAlert(t *testing.T, c *harness.Client, base, kind string) bool {
	t.Helper()
	r := c.DoURL(http.MethodGet, base+"/api/v1/alerts", nil)
	wantStatus(t, "alerts", r, http.StatusOK)
	var out alertsBody
	r.JSON(t, &out)
	for _, a := range out.Alerts {
		if a.Kind == kind {
			return true
		}
	}
	return false
}

func waitAlert(t *testing.T, c *harness.Client, base string, want bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if hasAlert(t, c, base, "tunnel_down") == want {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("tunnel_down Alert raised = %v, want %v", !want, want)
}

func TestTunnelRepairGivesADownHubANewTunnel(t *testing.T) {
	t.Parallel()
	hub := startForRepair(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	home := hub.Home(t).WithTimeout(time.Minute)
	token := harness.TunnelToken("n3w-s3cret")

	// While the Tunnel is healthy, the Core's address offers nothing.
	if st := repairStatus(t, home); st.Open {
		t.Fatalf("Tunnel Repair open with the Tunnel healthy: %+v", st)
	}
	// Nor may a browser remember being sent away.
	if r := home.Get("/tunnel-repair"); r.StatusCode != http.StatusPermanentRedirect || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("the repair page with the Tunnel healthy: %s, Cache-Control %q", r.Status, r.Header.Get("Cache-Control"))
	}
	wantError(t, "repairing a healthy Tunnel", repair(home, admin.recoveryCode, token, ""), http.StatusConflict, "tunnel_repair_closed")
	if hasAlert(t, admin.client, hub.URL, "tunnel_down") {
		t.Fatal("a tunnel_down Alert with the Tunnel healthy")
	}

	// Down, but not yet for the threshold: still nothing.
	takeTunnelDown(t, hub)
	if st := repairStatus(t, home); st.Open {
		t.Fatalf("Tunnel Repair open before the threshold: %+v", st)
	}

	// Past the threshold: the page, an Alert, and only through the Core's
	// own address.
	if st := waitRepairOpen(t, home); st.Domain != harness.Domain || st.Change != nil {
		t.Fatalf("Tunnel Repair = %+v", st)
	}
	if r := home.Get("/tunnel-repair"); r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "<div id=\"root\">") {
		t.Fatalf("the repair page: %s %s", r.Status, r.Body)
	}
	if r := home.Get("/"); r.StatusCode != http.StatusFound || r.Header.Get("Location") != "/tunnel-repair" {
		t.Fatalf("the Core's address during Tunnel Repair: %s, Location %q", r.Status, r.Header.Get("Location"))
	}
	if r := home.Get("/api/v1/session"); r.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("the rest of the Hub at the Core's address during Tunnel Repair: %s", r.Status)
	}
	waitAlert(t, admin.client, hub.URL, true)
	wantError(t, "repairing through the Tunnel", admin.client.Post("/api/v1/tunnel-repair",
		map[string]string{"recoveryCode": admin.recoveryCode, "token": token}), http.StatusForbidden, "not_at_core_address")

	// The recovery code is asked for, never a password.
	wantError(t, "a wrong recovery code", repair(home, "AAAAA-BBBBB-CCCCC-DDDDD-EEEEE-FFFFF", token, ""), http.StatusUnauthorized, "bad_recovery_code")
	wantError(t, "the Admin's password", repair(home, admin.password, token, ""), http.StatusUnauthorized, "bad_recovery_code")

	// A token that does not connect saves nothing, and says why.
	r := repair(home, admin.recoveryCode, harness.TunnelToken("refused"), "")
	wantError(t, "a token that does not connect", r, http.StatusBadGateway, "tunnel_not_connected")
	if !strings.Contains(string(r.Body), "Invalid tunnel secret") {
		t.Fatalf("no cloudflared logs in %s", r.Body)
	}
	// (The stand-in connects with the saved token again, which a revoked
	// token would not: take it down once more.)
	takeTunnelDown(t, hub)
	waitRepairOpen(t, home)

	// The settings' change is not served at the Core's address, and one
	// waiting there gives way to the repair: only one is ever under way.
	if r := home.Post("/api/v1/tunnel/change", map[string]string{"domain": "elsewhere.example.org"}); r.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("changing the Tunnel from settings at the Core's address: %s %s", r.Status, r.Body)
	}
	_, settingsLink := changeLink(t, startChange(t, admin.client, "", "elsewhere.example.org"))
	if c := changeSettles(t, admin.client); c.State != "verifying" {
		t.Fatalf("a change from settings = %+v", c)
	}
	wantError(t, "a wrong recovery code during a change", repair(home, "wrong", token, ""), http.StatusUnauthorized, "bad_recovery_code")
	if c := changeSettles(t, admin.client); c.State != "verifying" {
		t.Fatalf("a change from settings after a wrong recovery code = %+v", c)
	}

	// The right code and a working token, with a new domain: the new
	// tunnel connects, and the routes to add and the link come back.
	const newDomain = "moved.example.org"
	// The page keeps asking meanwhile, and stays open throughout.
	repaired := make(chan *harness.Response, 1)
	go func() {
		repaired <- repair(home, " "+strings.ToLower(admin.recoveryCode)+" ", token, "https://Moved.example.org/")
	}()
	for r = nil; r == nil; {
		select {
		case r = <-repaired:
		case <-time.After(50 * time.Millisecond):
			if st := repairStatus(t, home); !st.Open {
				t.Fatal("Tunnel Repair closed while the new token was being checked")
			}
		}
	}
	wantStatus(t, "repairing", r, http.StatusOK)
	var began struct{ Change tunnelChange }
	r.JSON(t, &began)
	c := began.Change
	if c.Domain != newDomain || c.HubURL != "https://hub."+newDomain || len(c.Routes) != 2 ||
		c.Routes[0].Hostname != "hub."+newDomain || c.Routes[1].Hostname != "*."+newDomain {
		t.Fatalf("the change = %+v", c)
	}
	link, err := url.Parse(c.URL)
	if err != nil || link.Host != "hub."+newDomain || link.Path != "/tunnel-repair" {
		t.Fatalf("the link %q", c.URL)
	}
	// Nothing is saved until the link arrives: the page stays open with
	// the change, and the Hub is still at its old domain.
	if st := repairStatus(t, home); !st.Open || st.Domain != harness.Domain || st.Change == nil || st.Change.Domain != newDomain || st.Change.URL != "" {
		t.Fatalf("Tunnel Repair waiting for its link = %+v", st)
	}
	edge := hub.Client(t)
	if r := arrive(edge, "https://hub.elsewhere.example.org", settingsLink); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the replaced change's address: %s", r.Status)
	}
	wantError(t, "the replaced change's link", arrive(edge, "https://hub."+newDomain, settingsLink), http.StatusGone, "link_invalid")
	wantError(t, "a change from settings during a repair", admin.client.Post("/api/v1/tunnel/change",
		map[string]string{"domain": "elsewhere.example.org"}), http.StatusConflict, "change_not_possible")
	verify := map[string]string{"token": link.Query().Get("token")}
	wantError(t, "the link at the old domain", edge.Post("/api/v1/tunnel-repair/verify", verify), http.StatusGone, "link_invalid")
	wantError(t, "the link at the Core's address", home.Post("/api/v1/tunnel-repair/verify", verify), http.StatusForbidden, "not_through_tunnel")

	// The browser follows the link through the new tunnel: saved.
	newHub := "https://hub." + newDomain
	if r := edge.DoURL(http.MethodGet, c.URL, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("opening the link: %s", r.Status)
	}
	r = edge.DoURL(http.MethodPost, newHub+"/api/v1/tunnel-repair/verify", verify)
	wantStatus(t, "following the link", r, http.StatusOK)
	wantError(t, "following the link twice", edge.DoURL(http.MethodPost, newHub+"/api/v1/tunnel-repair/verify", verify), http.StatusGone, "link_invalid")

	// The domain moved, so every earlier session ended.
	replay := hub.ClientAt(t, newHub)
	replay.SetCookies(admin.client.Cookies())
	wantStatus(t, "a session from before the repair", replay.Get("/api/v1/session"), http.StatusUnauthorized)

	// The page closes, and the Core's address sends browsers to the Hub.
	if st := repairStatus(t, home); st.Open || st.Domain != newDomain {
		t.Fatalf("Tunnel Repair after the repair = %+v", st)
	}
	if r := home.Get("/tunnel-repair"); r.StatusCode != http.StatusPermanentRedirect || r.Header.Get("Location") != newHub+"/tunnel-repair" {
		t.Fatalf("the repair page after the repair: %s, Location %q", r.Status, r.Header.Get("Location"))
	}
	wantError(t, "repairing again", repair(home, admin.recoveryCode, token, ""), http.StatusConflict, "tunnel_repair_closed")

	// The Admin reaches the Hub through the Tunnel at its new domain, sees
	// it connected, and the Alert clears.
	again := hub.Client(t)
	r = again.DoURL(http.MethodPost, newHub+"/api/v1/session", map[string]string{
		"username": "ana", "password": admin.password, "code": admin.auth.code()})
	wantStatus(t, "signing in at the new domain", r, http.StatusOK)
	r = again.DoURL(http.MethodGet, newHub+"/api/v1/tunnel", nil)
	wantStatus(t, "the Tunnel", r, http.StatusOK)
	var st tunnelStatus
	r.JSON(t, &st)
	if !st.Connected || st.Domain != newDomain || st.HubURL != newHub {
		t.Fatalf("the Tunnel after the repair = %+v", st)
	}
	waitAlert(t, again, newHub, false)

	// Repeated wrong codes are rate-limited, and then even the right one
	// waits.
	takeTunnelDown(t, hub)
	waitRepairOpen(t, home)
	for i := 1; i < 5; i++ {
		wantError(t, "a wrong recovery code", repair(home, "wrong", token, ""), http.StatusUnauthorized, "bad_recovery_code")
	}
	wantError(t, "the fifth wrong code", repair(home, "wrong", token, ""), http.StatusTooManyRequests, "too_many_attempts")
	wantError(t, "the right code after too many", repair(home, admin.recoveryCode, token, ""), http.StatusTooManyRequests, "too_many_attempts")
}

func TestTunnelRepairIsOnlyForTheHomeNetwork(t *testing.T) {
	t.Parallel()
	hub := startForRepair(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	takeTunnelDown(t, hub)
	waitRepairOpen(t, hub.Home(t))
	waitAlert(t, admin.client, hub.URL, true)

	// The Tunnel comes back by itself: the page and the Alert go.
	if out, err := exec.Command("docker", "unpause", hub.Project()+"-cloudflared").CombinedOutput(); err != nil {
		t.Fatalf("bringing the Tunnel back: %v\n%s", err, out)
	}
	if st := repairStatus(t, hub.Home(t)); st.Open {
		t.Fatalf("Tunnel Repair open once the Tunnel is back: %+v", st)
	}
	waitAlert(t, admin.client, hub.URL, false)
	takeTunnelDown(t, hub)
	waitRepairOpen(t, hub.Home(t))

	// Count only a documentation range as home, so this test's own
	// address is outside it.
	hub.SetEnv(t, "OLLINONE_HOME_NETWORKS", "192.0.2.0/24")
	time.Sleep(2 * repairAfter)
	away := hub.Home(t).WithTimeout(time.Minute)
	wantError(t, "Tunnel Repair from outside", away.Get("/api/v1/tunnel-repair"), http.StatusForbidden, "not_home_network")
	wantError(t, "repairing from outside", repair(away, admin.recoveryCode, harness.TunnelToken("n3w"), ""), http.StatusForbidden, "not_home_network")
	r := away.DoWithHeaders(http.MethodPost, "/api/v1/tunnel-repair",
		map[string]string{"recoveryCode": admin.recoveryCode, "token": harness.TunnelToken("n3w")},
		http.Header{"X-Forwarded-For": {"192.0.2.10"}})
	wantError(t, "repairing with a spoofed X-Forwarded-For", r, http.StatusForbidden, "not_home_network")
	if r := away.Get("/tunnel-repair"); r.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("the repair page from outside: %s", r.Status)
	}
}
