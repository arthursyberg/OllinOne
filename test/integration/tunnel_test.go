//go:build integration

package integration

import (
	"net/http"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type tunnelStatus struct {
	Domain    string
	TunnelID  string
	Connected bool
	HubURL    string
	Origin    string
}

func getTunnel(t *testing.T, admin *harness.Client) tunnelStatus {
	t.Helper()
	r := admin.Get("/api/v1/tunnel")
	wantStatus(t, "the Tunnel's status", r, http.StatusOK)
	var st tunnelStatus
	r.JSON(t, &st)
	return st
}

func TestEveryAppIsReachedThroughTheTunnel(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: withSisterApp})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	invite(t, hub, admin, "bo", "correct horse battery")
	bo := signedInClient(t, hub, "bo", "correct horse battery")

	// Admins see the Tunnel set up in first-run setup, connected.
	want := tunnelStatus{Domain: harness.Domain, TunnelID: "6ff42ae2-765d-4adf-8112-31c55c1551ef", Connected: true,
		HubURL: hub.URL, Origin: "http://caddy:8081"}
	if st := getTunnel(t, admin); st != want {
		t.Fatalf("the Tunnel = %+v, want %+v", st, want)
	}
	wantError(t, "a User reading the Tunnel", bo.Get("/api/v1/tunnel"), http.StatusForbidden, "admin_only")

	// Nothing turns it off.
	for _, method := range []string{http.MethodDelete, http.MethodPut} {
		if r := admin.Do(method, "/api/v1/tunnel", map[string]string{}); r.StatusCode != http.StatusNotFound && r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/v1/tunnel: %s %s", method, r.Status, r.Body)
		}
	}
	if st := getTunnel(t, admin); !st.Connected {
		t.Fatalf("the Tunnel after trying to turn it off = %+v", st)
	}

	// An App installed after setup is at its address under the domain,
	// and signs Users in through the Hub's issuer there.
	wantAppUnderTheDomain(t, hub, admin)
	if who := continueToApp(t, bo, openApp(t, bo)); who.Username != "bo" || who.UserinfoUsername != "bo" {
		t.Fatalf("the App sees %+v through the Tunnel, want bo", who)
	}
	// A phone connected now gets the Hub's address under the domain.
	if c := qrCodes(t, admin)[notesID]; c == nil || c.Hub != hub.URL {
		t.Fatalf("the QR code is %+v, want the Hub at %s", c, hub.URL)
	}
	// Names the Hub does not serve answer nothing through the Tunnel.
	if r := admin.DoURL(http.MethodGet, "https://other."+harness.Domain+"/", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown name through the Tunnel: %s", r.Status)
	}

	// The Tunnel survives a Hub restart.
	hub.Restart(t, "hub")
	admin = signedInAgain(t, hub, admin)
	if st := getTunnel(t, admin); st != want {
		t.Fatalf("the Tunnel after a restart = %+v", st)
	}
	wantAppUnderTheDomain(t, hub, admin)
}

func wantAppUnderTheDomain(t *testing.T, hub *harness.Hub, admin *harness.Client) {
	t.Helper()
	if apps := installedApps(t, admin); len(apps) != 1 || apps[0].URL != notesURL {
		t.Fatalf("installed Apps = %+v, want notes at %s", apps, notesURL)
	}
	for key, want := range map[string]string{
		"OLLINONE_APP_URL":     notesURL,
		"OLLINONE_OIDC_ISSUER": hub.URL + "/oidc",
	} {
		if v, _ := appEnv(t, admin, notesURL, key); v != want {
			t.Fatalf("the App's %s = %q, want %q", key, v, want)
		}
	}
	var discovery struct{ Issuer string }
	admin.Get("/oidc/.well-known/openid-configuration").JSON(t, &discovery)
	if discovery.Issuer != hub.URL+"/oidc" {
		t.Fatalf("the issuer = %q", discovery.Issuer)
	}
}
