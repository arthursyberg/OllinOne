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

// movedDomain is the domain the Admin moves the Hub to in these tests.
const movedDomain = "ollinone-moved.example.org"

const (
	movedHubURL   = "https://hub." + movedDomain
	movedNotesURL = "https://notes." + movedDomain
)

// otherTunnelID is another tunnel in the Admin's Cloudflare account.
const otherTunnelID = "0b0c3d5e-1f2a-4b6c-8d9e-a1b2c3d4e5f6"

// tunnelChange is a change of the Tunnel's token or domain as the API
// shows it.
type tunnelChange struct {
	State    string
	Domain   string
	TunnelID string
	HubURL   string
	Routes   []struct{ Hostname, Service string }
	URL      string
	Logs     []string
}

// startChange asks for a change of the Tunnel's token or domain and
// returns it, with the link that verifies it.
func startChange(t *testing.T, admin *harness.Client, token, domain string) tunnelChange {
	t.Helper()
	r := admin.Post("/api/v1/tunnel/change", map[string]string{"token": token, "domain": domain})
	wantStatus(t, "changing the Tunnel", r, http.StatusAccepted)
	var c tunnelChange
	r.JSON(t, &c)
	if c.State != "connecting" {
		t.Fatalf("a change just asked for = %+v, want it connecting", c)
	}
	return c
}

// changeSettles waits until the change waits for a browser or has ended,
// and returns it.
func changeSettles(t *testing.T, admin *harness.Client) tunnelChange {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		r := admin.Get("/api/v1/tunnel/change")
		wantStatus(t, "the Tunnel's change", r, http.StatusOK)
		var c tunnelChange
		r.JSON(t, &c)
		if (c.State != "connecting" && c.State != "undoing" && c.State != "moving") || time.Now().After(deadline) {
			return c
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// changeLink splits a change's link into the address it leads to and its
// one-time token.
func changeLink(t *testing.T, c tunnelChange) (string, string) {
	t.Helper()
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Path != "/tunnel-change" || u.Query().Get("token") == "" {
		t.Fatalf("the change's link is %q, want https://hub.<domain>/tunnel-change?token=...", c.URL)
	}
	return "https://" + u.Host, u.Query().Get("token")
}

// arrive does what the page at the change's link does: it tells the Hub
// the browser reached it there, through the Tunnel.
func arrive(c *harness.Client, hubURL, token string) *harness.Response {
	return c.DoURL(http.MethodPost, hubURL+"/api/v1/tunnel/change/verify", map[string]string{"token": token})
}

func TestAnAdminChangesTheTunnelsTokenAndDomain(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t,
		harness.WithEnv("OLLINONE_TUNNEL_CHECK_TIMEOUT", "5s"),
		harness.WithEnv("OLLINONE_SETUP_TOKEN_LIFETIME", "5s"))
	ana := setUpAdminWithSecondFactor(t, hub, "ana")
	admin := ana.client
	bo := invite(t, hub, admin, "bo", "correct horse battery")
	before := getTunnel(t, admin)

	// Only Admins.
	wantError(t, "a User changing the Tunnel", bo.Post("/api/v1/tunnel/change", map[string]string{"domain": movedDomain}),
		http.StatusForbidden, "admin_only")
	wantError(t, "a User reading a change", bo.Get("/api/v1/tunnel/change"), http.StatusForbidden, "admin_only")
	wantError(t, "no change yet", admin.Get("/api/v1/tunnel/change"), http.StatusNotFound, "no_tunnel_change")

	// What is not a token, a domain or a change is refused at once.
	wantError(t, "changing to an API token", admin.Post("/api/v1/tunnel/change", map[string]string{"token": "pZr9JY8gq4Hk3nVQ2bLx7mTt0aWc5dEf1uRi6sOy"}),
		http.StatusBadRequest, "bad_token")
	wantError(t, "changing to a home domain", admin.Post("/api/v1/tunnel/change", map[string]string{"domain": "hub.home.arpa"}),
		http.StatusBadRequest, "bad_domain")
	wantError(t, "changing nothing", admin.Post("/api/v1/tunnel/change", map[string]string{"domain": strings.ToUpper(harness.Domain)}),
		http.StatusBadRequest, "no_change")
	// Cloudflare leads a name to one tunnel at a time, so another tunnel
	// needs another domain.
	wantError(t, "another tunnel on the same domain", admin.Post("/api/v1/tunnel/change", map[string]string{"token": harness.TunnelTokenFor(otherTunnelID, "n3w")}),
		http.StatusBadRequest, "other_tunnel")

	// A token that never connects leaves the Hub as it was, and the
	// Admin sees cloudflared's own words.
	c := startChange(t, admin, harness.TunnelTokenFor(otherTunnelID, "refused"), movedDomain)
	_, token := changeLink(t, c)
	if c = changeSettles(t, admin); c.State != "failed" || !strings.Contains(strings.Join(c.Logs, "\n"), "Unauthorized") {
		t.Fatalf("a change to a token Cloudflare refuses = %+v, want failed with cloudflared's reason", c)
	}
	wantError(t, "arriving for a failed change", arrive(hub.Client(t), hub.URL, token), http.StatusGone, "link_invalid")
	if st := getTunnel(t, admin); st != before {
		t.Fatalf("the Tunnel after a token that never connected = %+v, want %+v", st, before)
	}

	// Routes that never verify leave the Hub as it was too, once the
	// link has run out.
	c = startChange(t, admin, "", movedDomain)
	_, token = changeLink(t, c)
	if c = changeSettles(t, admin); c.State != "verifying" {
		t.Fatalf("a change of domain = %+v, want it verifying", c)
	}
	// The link works only at the new address.
	wantError(t, "arriving at the old address", arrive(hub.Client(t), hub.URL, token), http.StatusGone, "link_invalid")
	time.Sleep(7 * time.Second)
	if c = changeSettles(t, admin); c.State != "expired" {
		t.Fatalf("a change never verified = %+v, want expired", c)
	}
	wantError(t, "arriving after the link ran out", arrive(hub.Client(t), hub.URL, token), http.StatusGone, "link_invalid")
	if r := arrive(hub.Client(t), movedHubURL, token); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the Hub still answers at the new domain after the link ran out: %s", r.Status)
	}
	if st := getTunnel(t, admin); st != before {
		t.Fatalf("the Tunnel after routes that never verified = %+v, want %+v", st, before)
	}
	wantStatus(t, "the Admin still signed in", admin.Get("/api/v1/session"), http.StatusOK)

	// A change can be called off while it is verified.
	startChange(t, admin, "", movedDomain)
	if c = changeSettles(t, admin); c.State != "verifying" {
		t.Fatalf("a change of domain = %+v, want it verifying", c)
	}
	wantStatus(t, "calling the change off", admin.Do(http.MethodDelete, "/api/v1/tunnel/change", nil), http.StatusOK)
	if c = changeSettles(t, admin); c.State != "cancelled" {
		t.Fatalf("a change called off = %+v", c)
	}
	if r := hub.Client(t).DoURL(http.MethodGet, movedHubURL+"/api/v1/health", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the Hub still answers at the new domain after the change was called off: %s", r.Status)
	}

	// Also while its token is still being checked.
	startChange(t, admin, harness.TunnelTokenFor(otherTunnelID, "refused"), movedDomain)
	wantError(t, "a second change", admin.Post("/api/v1/tunnel/change", map[string]string{"domain": movedDomain}),
		http.StatusConflict, "change_not_possible")
	time.Sleep(3 * time.Second)
	wantStatus(t, "calling the check off", admin.Do(http.MethodDelete, "/api/v1/tunnel/change", nil), http.StatusOK)
	if c = changeSettles(t, admin); c.State != "cancelled" {
		t.Fatalf("a check called off = %+v", c)
	}
	if st := getTunnel(t, admin); st != before {
		t.Fatalf("the Tunnel after a check was called off = %+v, want %+v", st, before)
	}
	wantError(t, "calling off nothing", admin.Do(http.MethodDelete, "/api/v1/tunnel/change", nil), http.StatusNotFound, "no_tunnel_change")

	// A Hub restarted during a change is back as it was, without it.
	c = startChange(t, admin, harness.TunnelToken("n3w"), "")
	_, token = changeLink(t, c)
	hub.Restart(t, "hub")
	admin, bo = signedInAgain(t, hub, admin), signedInAgain(t, hub, bo)
	wantError(t, "a change after a restart", admin.Get("/api/v1/tunnel/change"), http.StatusNotFound, "no_tunnel_change")
	wantError(t, "arriving after a restart", arrive(hub.Client(t), hub.URL, token), http.StatusGone, "link_invalid")

	// A new token for the same tunnel: once a browser reaches the Hub
	// through it, it is saved, and the Hub keeps working.
	c = startChange(t, admin, "cloudflared service install "+harness.TunnelToken("n3w"), "")
	at, token := changeLink(t, c)
	if at != hub.URL {
		t.Fatalf("a change of token is verified at %s, want %s", at, hub.URL)
	}
	if c = changeSettles(t, admin); c.State != "verifying" {
		t.Fatalf("a change of token = %+v, want it verifying", c)
	}
	wantStatus(t, "arriving with the new token", arrive(hub.Client(t), at, token), http.StatusOK)
	if c = changeSettles(t, admin); c.State != "done" {
		t.Fatalf("a verified change = %+v", c)
	}
	wantError(t, "arriving twice", arrive(hub.Client(t), at, token), http.StatusGone, "link_invalid")
	if st := getTunnel(t, admin); st.TunnelID != harness.TunnelID || st.Domain != harness.Domain || !st.Connected {
		t.Fatalf("the Tunnel after a new token = %+v", st)
	}
	wantStatus(t, "bo still signed in after a new token", bo.Get("/api/v1/session"), http.StatusOK)

	// A new domain, with another tunnel too: the Hub answers there, its issuer moves, and every
	// earlier session stops working.
	c = startChange(t, admin, harness.TunnelTokenFor(otherTunnelID, "s3cret"), " https://"+strings.ToUpper(movedDomain)+"/ ")
	at, token = changeLink(t, c)
	if at != movedHubURL || c.Domain != movedDomain || c.HubURL != movedHubURL {
		t.Fatalf("a change of domain = %+v, verified at %s", c, at)
	}
	changeSettles(t, admin)
	browser := hub.ClientAt(t, movedHubURL)
	wantStatus(t, "arriving at the new domain", arrive(browser, at, token), http.StatusOK)
	oldHubURL := hub.URL
	hub.MovedTo(movedDomain)

	if r := hub.ClientAt(t, oldHubURL).Get("/api/v1/health"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the Hub still answers at its old domain: %s", r.Status)
	}
	var discovery struct{ Issuer string }
	browser.Get("/oidc/.well-known/openid-configuration").JSON(t, &discovery)
	if discovery.Issuer != movedHubURL+"/oidc" {
		t.Fatalf("the issuer after the move = %q", discovery.Issuer)
	}
	for who, old := range map[string]*harness.Client{"ana": admin, "bo": bo} {
		replay := hub.ClientAt(t, movedHubURL)
		replay.SetCookies(old.Cookies())
		wantStatus(t, who+"'s old session at the new domain", replay.Get("/api/v1/session"), http.StatusUnauthorized)
	}
	moved := hub.ClientAt(t, movedHubURL)
	wantStatus(t, "signing in at the new domain",
		signIn(moved, map[string]string{"username": "ana", "password": ana.password, "code": ana.auth.code()}), http.StatusOK)
	if st := getTunnel(t, moved); st.Domain != movedDomain || st.HubURL != movedHubURL || st.TunnelID != otherTunnelID || !st.Connected {
		t.Fatalf("the Tunnel after the move = %+v", st)
	}
	// The Core's own address now sends browsers to the new domain.
	if r := hub.Home(t).Get("/"); r.StatusCode != http.StatusPermanentRedirect || !strings.HasPrefix(r.Header.Get("Location"), movedHubURL) {
		t.Fatalf("the Core's address after the move: %s to %q", r.Status, r.Header.Get("Location"))
	}

	// The move survives a restart.
	hub.Restart(t, "hub")
	if st := getTunnel(t, signedInAgain(t, hub, moved)); st.Domain != movedDomain {
		t.Fatalf("the Tunnel after a restart = %+v", st)
	}
}

func TestMovingTheHubMovesEveryApp(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: withSisterApp})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	app := hub.Client(t)
	if r := app.DoURL(http.MethodPost, notesURL+"/notes", map[string]string{"text": "milk"}); r.StatusCode != http.StatusCreated {
		t.Fatalf("adding a note: %s %s", r.Status, r.Body)
	}
	invite(t, hub, admin, "bo", "correct horse battery")

	phone := pair(t, hub, admin, notesID, "Ana's phone")
	c := startChange(t, admin, "", movedDomain)
	at, token := changeLink(t, c)
	if c = changeSettles(t, admin); c.State != "verifying" {
		t.Fatalf("a change of domain = %+v", c)
	}
	// Until it is verified, the App stays where it was.
	if v, _ := appEnv(t, app, notesURL, "OLLINONE_APP_URL"); v != notesURL {
		t.Fatalf("the App's address while the change is verified = %q", v)
	}
	wantStatus(t, "arriving at the new domain", arrive(hub.ClientAt(t, movedHubURL).WithTimeout(5*time.Minute), at, token), http.StatusOK)
	hub.MovedTo(movedDomain)

	// The App answers at the new domain with its data, signs Users in
	// through the new issuer, and is gone from the old one.
	for key, want := range map[string]string{
		"OLLINONE_APP_URL":     movedNotesURL,
		"OLLINONE_OIDC_ISSUER": movedHubURL + "/oidc",
	} {
		if v, _ := appEnv(t, app, movedNotesURL, key); v != want {
			t.Fatalf("after the move, the App's %s = %q, want %q", key, v, want)
		}
	}
	var notes struct{ Notes []string }
	app.DoURL(http.MethodGet, movedNotesURL+"/notes", nil).JSON(t, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0] != "milk" {
		t.Fatalf("notes at the new domain = %v", notes.Notes)
	}
	if r := app.DoURL(http.MethodGet, notesURL+"/healthz", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("the App still answers at the old domain: %s", r.Status)
	}
	// Tokens from before the move are refused at the new issuer.
	phone.issuer = movedHubURL + "/oidc"
	if r := phone.refresh(); r.StatusCode != http.StatusBadRequest || !strings.Contains(string(r.Body), "invalid_grant") {
		t.Fatalf("a refresh token from before the move: %s %s", r.Status, r.Body)
	}
	bo := hub.ClientAt(t, movedHubURL)
	wantStatus(t, "bo signs in at the new domain", signIn(bo, map[string]string{"username": "bo", "password": "correct horse battery"}), http.StatusOK)
	// Once signed in again, a phone finds the App at the new domain.
	if c := qrCodes(t, bo)[notesID]; c == nil || c.Hub != movedHubURL {
		t.Fatalf("after the move the QR code is %+v, want the Hub at %s", c, movedHubURL)
	}
	phone = pair(t, hub, bo, notesID, "Bo's phone")
	if phone.appURL != movedNotesURL {
		t.Fatalf("the phone is told its App is at %q, want %s", phone.appURL, movedNotesURL)
	}
	wantStatus(t, "the phone calling its App after the move", phone.callApp(phone.appURL), http.StatusOK)
	r, signInAt := follow(t, bo, movedNotesURL+"/login")
	if r.StatusCode != http.StatusOK || signInAt.Host != "hub."+movedDomain || signInAt.Path != "/app-sign-in" {
		t.Fatalf("opening the App ended at %s with %s, want the Hub's sign-in page at the new domain", signInAt, r.Status)
	}
	r = bo.Post("/api/v1/app-sign-in", map[string]string{"request": signInAt.Query().Get("request")})
	wantStatus(t, "continuing to the App", r, http.StatusOK)
	var next struct{ Redirect string }
	r.JSON(t, &next)
	r, back := follow(t, bo, next.Redirect)
	var who appUser
	if r.StatusCode == http.StatusOK {
		r.JSON(t, &who)
	}
	if back.Host != "notes."+movedDomain || who.Username != "bo" || who.UserinfoUsername != "bo" {
		t.Fatalf("back at the App at %s: %s %s", back, r.Status, r.Body)
	}
}
