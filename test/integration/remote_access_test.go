//go:build integration

package integration

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// remoteDomain is the Admin's own domain in these tests. Test clients
// send every name to the stack, as Cloudflare would through the tunnel.
const remoteDomain = "ollinone-it.example.com"

const (
	remoteHubURL   = "https://hub." + remoteDomain
	remoteNotesURL = "https://notes." + remoteDomain
)

// tunnelToken makes a token of the shape Cloudflare gives out. The
// cloudflared stand-in never connects with the secret "refused".
func tunnelToken(secret string) string {
	s := base64.StdEncoding.EncodeToString([]byte(secret))
	return base64.StdEncoding.EncodeToString([]byte(
		`{"a":"0123456789abcdef0123456789abcdef","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef","s":"` + s + `"}`))
}

type remoteAccess struct {
	On        bool
	Domain    string
	TunnelID  string
	Connected bool
	HubURL    string
	Origin    string
	Logs      []string
}

func getRemoteAccess(t *testing.T, admin *harness.Client) remoteAccess {
	t.Helper()
	r := admin.Get("/api/v1/remote-access")
	wantStatus(t, "remote access status", r, http.StatusOK)
	var ra remoteAccess
	r.JSON(t, &ra)
	return ra
}

func putRemoteAccess(admin *harness.Client, domain, token string) *harness.Response {
	body := map[string]string{}
	if domain != "" {
		body["domain"] = domain
	}
	if token != "" {
		body["token"] = token
	}
	return admin.Do(http.MethodPut, "/api/v1/remote-access", body)
}

// throughTunnel sends a request the way cloudflared does: plain HTTP to
// Caddy's server for the tunnel, for host. It returns wget's output, or
// "" if the request failed.
func throughTunnel(t *testing.T, hub *harness.Hub, host, path string) string {
	t.Helper()
	out, err := hub.ComposeErr("exec", "-T", "caddy", "wget", "-q", "-O", "-", "-T", "5",
		"--header", "Host: "+host, "http://127.0.0.1:8081"+path)
	if err != nil {
		return ""
	}
	return out
}

// signInAppRemotely signs username in at the Hub's remote address on a new
// client, opens the App at its remote address, and returns who the App
// says is signed in.
func signInAppRemotely(t *testing.T, hub *harness.Hub, username, password string) appUser {
	t.Helper()
	c := hub.Client(t)
	wantStatus(t, "signing in remotely", c.DoURL(http.MethodPost, remoteHubURL+"/api/v1/session",
		map[string]string{"username": username, "password": password}), http.StatusOK)
	r, at := follow(t, c, remoteNotesURL+"/login")
	if r.StatusCode != http.StatusOK || at.Host != "hub."+remoteDomain || at.Path != "/app-sign-in" {
		t.Fatalf("opening the App remotely ended at %s with %s %s, want the Hub's remote sign-in page", at, r.Status, r.Body)
	}
	r = c.DoURL(http.MethodPost, remoteHubURL+"/api/v1/app-sign-in", map[string]string{"request": at.Query().Get("request")})
	wantStatus(t, "continuing to the App remotely", r, http.StatusOK)
	var next struct{ Redirect string }
	r.JSON(t, &next)
	if u, err := url.Parse(next.Redirect); err != nil || u.Host != "hub."+remoteDomain {
		t.Fatalf("the Hub continues the sign-in at %q, want its remote address", next.Redirect)
	}
	r, at = follow(t, c, next.Redirect)
	if r.StatusCode != http.StatusOK || at.Host != "notes."+remoteDomain || at.Path != "/me" {
		t.Fatalf("going back to the App remotely ended at %s with %s %s", at, r.Status, r.Body)
	}
	var who appUser
	r.JSON(t, &who)
	return who
}

func TestAdminTurnsRemoteAccessOnAndOff(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: withSisterApp})
	hub := harness.Start(t, harness.WithOfficialSource(source),
		harness.WithEnv("OLLINONE_CLOUDFLARED_IMAGE", harness.CloudflaredStub(t)),
		harness.WithEnv("OLLINONE_TUNNEL_CHECK_TIMEOUT", "5s"))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	app := hub.Client(t)
	if r := app.DoURL(http.MethodPost, notesURL+"/notes", map[string]string{"text": "milk"}); r.StatusCode != http.StatusCreated {
		t.Fatalf("adding a note: %s %s", r.Status, r.Body)
	}
	invite(t, hub, admin, "bo", "correct horse battery")

	// Off until set up, and only for Admins.
	if ra := getRemoteAccess(t, admin); ra.On || ra.Domain != "" || ra.Origin != "http://caddy:8081" {
		t.Fatalf("a new Hub's remote access = %+v", ra)
	}
	wantError(t, "a User reading remote access", signedInClient(t, hub, "bo", "correct horse battery").Get("/api/v1/remote-access"),
		http.StatusForbidden, "admin_only")
	if throughTunnel(t, hub, "notes."+remoteDomain, "/healthz") != "" {
		t.Fatal("Caddy serves the tunnel while remote access is off")
	}

	// What is not a token or a domain is refused before anything runs.
	wantError(t, "turning on with an API token", putRemoteAccess(admin, remoteDomain, "pZr9JY8gq4Hk3nVQ2bLx7mTt0aWc5dEf1uRi6sOy"),
		http.StatusBadRequest, "bad_token")
	wantError(t, "turning on with a home domain", putRemoteAccess(admin, "hub.home.arpa", tunnelToken("s3cret")),
		http.StatusBadRequest, "bad_domain")
	wantError(t, "turning on again before any setup", putRemoteAccess(admin, "", ""), http.StatusBadRequest, "not_set_up")

	// A tunnel that does not connect is checked before saving: the Admin
	// sees cloudflared's own words, and nothing changes.
	r := putRemoteAccess(admin, remoteDomain, "cloudflared service install "+tunnelToken("refused"))
	wantError(t, "turning on with a token Cloudflare refuses", r, http.StatusBadGateway, "tunnel_not_connected")
	var failed remoteAccess
	r.JSON(t, &failed)
	if !strings.Contains(strings.Join(failed.Logs, "\n"), "Unauthorized") {
		t.Fatalf("the failed check shows logs %q, want cloudflared's reason", failed.Logs)
	}
	if ra := getRemoteAccess(t, admin); ra.On {
		t.Fatalf("remote access after a failed check = %+v", ra)
	}
	if v, _ := appEnv(t, app, notesURL, "OLLINONE_APP_URL"); v != notesURL {
		t.Fatalf("the App's address after a failed check = %q", v)
	}

	// The Admin pastes the token from the dashboard's install command.
	r = putRemoteAccess(admin, " https://"+strings.ToUpper(remoteDomain)+"/ ", "sudo cloudflared service install "+tunnelToken("s3cret"))
	wantStatus(t, "turning remote access on", r, http.StatusOK)
	var on remoteAccess
	r.JSON(t, &on)
	if !on.On || !on.Connected || on.Domain != remoteDomain || on.HubURL != remoteHubURL ||
		on.TunnelID != "6ff42ae2-765d-4adf-8112-31c55c1551ef" {
		t.Fatalf("remote access turned on = %+v", on)
	}
	wantRemoteOn(t, hub, admin, app)

	// Every App is reachable remotely with the same sign-in, without a
	// reinstall: its data is still there.
	if who := signInAppRemotely(t, hub, "bo", "correct horse battery"); who.Username != "bo" || who.UserinfoUsername != "bo" {
		t.Fatalf("the App sees %+v remotely, want bo", who)
	}
	var notes struct{ Notes []string }
	app.DoURL(http.MethodGet, remoteNotesURL+"/notes", nil).JSON(t, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0] != "milk" {
		t.Fatalf("notes at the App's remote address = %v", notes.Notes)
	}

	// Remote access survives a Hub restart.
	hub.Restart(t, "hub")
	admin = signedInAgain(t, hub, admin)
	if ra := getRemoteAccess(t, admin); !ra.On || !ra.Connected {
		t.Fatalf("remote access after a Hub restart = %+v", ra)
	}
	wantRemoteOn(t, hub, admin, app)

	// Off at any time: the remote addresses go, and the App is back to its
	// home address with the Hub's home issuer.
	r = admin.Do(http.MethodDelete, "/api/v1/remote-access", nil)
	wantStatus(t, "turning remote access off", r, http.StatusOK)
	if ra := getRemoteAccess(t, admin); ra.On || ra.Domain != remoteDomain {
		t.Fatalf("remote access turned off = %+v", ra)
	}
	wantRemoteOff(t, hub, admin, app)
	request := openApp(t, admin)
	if who := continueToApp(t, admin, request); who.Username != "ana" {
		t.Fatalf("the App sees %+v at home after remote access went off", who)
	}

	// On again, as it was last set up, with nothing pasted.
	wantStatus(t, "turning remote access on again", putRemoteAccess(admin, "", ""), http.StatusOK)
	wantRemoteOn(t, hub, admin, app)
}

func wantRemoteOn(t *testing.T, hub *harness.Hub, admin, app *harness.Client) {
	t.Helper()
	for key, want := range map[string]string{
		"OLLINONE_APP_URL":     remoteNotesURL,
		"OLLINONE_OIDC_ISSUER": remoteHubURL + "/oidc",
	} {
		if v, _ := appEnv(t, app, notesURL, key); v != want {
			t.Fatalf("with remote access on, the App's %s = %q, want %q", key, v, want)
		}
	}
	if apps := installedAppsWithRemote(t, admin); len(apps) != 1 || apps[0].RemoteURL != remoteNotesURL {
		t.Fatalf("installed Apps with remote access on = %+v", apps)
	}
	// A phone connected now gets the address that works away from home.
	if c := connectPhone(t, admin, notesID); c.Hub != remoteHubURL {
		t.Fatalf("Pairing with remote access on hands phones %q, want %q", c.Hub, remoteHubURL)
	}
	var discovery struct{ Issuer string }
	app.DoURL(http.MethodGet, remoteHubURL+"/oidc/.well-known/openid-configuration", nil).JSON(t, &discovery)
	if discovery.Issuer != remoteHubURL+"/oidc" {
		t.Fatalf("the issuer with remote access on = %q", discovery.Issuer)
	}
	// cloudflared reaches the Hub and the App through Caddy's server for
	// the tunnel; nothing else is served there.
	if out := throughTunnel(t, hub, "notes."+remoteDomain, "/healthz"); out == "" {
		t.Fatal("the App does not answer through the tunnel")
	}
	if out := throughTunnel(t, hub, "hub."+remoteDomain, "/api/v1/health"); !strings.Contains(out, "ok") {
		t.Fatalf("the Hub answers %q through the tunnel", out)
	}
	if out := throughTunnel(t, hub, "other."+remoteDomain, "/"); out != "" {
		t.Fatalf("an unknown name answers %q through the tunnel", out)
	}
}

func wantRemoteOff(t *testing.T, hub *harness.Hub, admin, app *harness.Client) {
	t.Helper()
	for key, want := range map[string]string{
		"OLLINONE_APP_URL":     notesURL,
		"OLLINONE_OIDC_ISSUER": hub.URL + "/oidc",
	} {
		if v, _ := appEnv(t, app, notesURL, key); v != want {
			t.Fatalf("with remote access off, the App's %s = %q, want %q", key, v, want)
		}
	}
	if apps := installedAppsWithRemote(t, admin); len(apps) != 1 || apps[0].RemoteURL != "" {
		t.Fatalf("installed Apps with remote access off = %+v", apps)
	}
	if c := connectPhone(t, admin, notesID); c.Hub != hub.URL {
		t.Fatalf("Pairing with remote access off hands phones %q, want %q", c.Hub, hub.URL)
	}
	if throughTunnel(t, hub, "notes."+remoteDomain, "/healthz") != "" {
		t.Fatal("Caddy still serves the tunnel after remote access went off")
	}
}

func installedAppsWithRemote(t *testing.T, c *harness.Client) []struct{ ID, URL, RemoteURL string } {
	t.Helper()
	var out struct {
		Apps []struct{ ID, URL, RemoteURL string }
	}
	c.Get("/api/v1/apps").JSON(t, &out)
	return out.Apps
}
