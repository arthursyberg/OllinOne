//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// An App names its own images, and each name is a host name on the App's
// network, which Caddy is on too. Whatever an App calls its images, Caddy
// must never send it what is meant for the Hub or for another App.

// servedBy asks url for the fixture App's /whoami several times, since
// Docker may answer a shared name with either container, and returns the
// address of the App that answered, or "" if none did.
func servedBy(c *harness.Client, url string) string {
	c = c.WithTimeout(15 * time.Second)
	for range 5 {
		r := c.DoURL(http.MethodGet, url+"/whoami", nil)
		var who struct{ AppURL string }
		if r.StatusCode == http.StatusOK && json.Unmarshal(r.Body, &who) == nil && who.AppURL != "" {
			return who.AppURL
		}
	}
	return ""
}

func TestAnAppWithAnImageNamedHubNeverGetsTheHubsRequests(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: func(m string) string {
			// The web container is "web"; a second one is "hub".
			_, image, _ := strings.Cut(m, "    image: ")
			image, _, _ = strings.Cut(image, "\n")
			return strings.Replace(m, "\nweb:\n", "  - name: hub\n    image: "+image+"\n\nweb:\n", 1)
		}})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	if r := install(admin, notesID); r.StatusCode != http.StatusCreated {
		t.Fatalf("install: %s %s", r.Status, r.Body)
	}
	c := hub.Client(t)
	notes := "https://notes." + harness.Domain
	reachesHubImage := func() bool {
		var r reach
		c.DoURL(http.MethodGet, notes+"/reach?addr=hub:8080", nil).JSON(t, &r)
		return r.Reachable
	}
	if !reachesHubImage() {
		t.Error("the App's containers cannot reach each other by image name")
	}

	hub.Compose(t, "stop", "hub")
	if app := servedBy(c, hub.URL); app != "" {
		t.Errorf("while the Hub is stopped, %s is served by the App at %s", hub.URL, app)
	}
	if app := servedBy(hub.Home(t), "http://"+hub.HomeHost); app != "" {
		t.Errorf("while the Hub is stopped, the Core's own address is served by the App at %s", app)
	}
	if app := servedBy(hub.Inside(t), "http://"+hub.HomeHost); app != "" {
		t.Errorf("while the Hub is stopped, the issuer's address inside the Core is served by the App at %s", app)
	}
	// Apps stay up without the Hub.
	if app := servedBy(c, notes); app != notes {
		t.Errorf("while the Hub is stopped, %s is served by %q", notes, app)
	}

	hub.Compose(t, "start", "hub")
	hub.WaitReady(t)
	if app := servedBy(c, notes); app != notes {
		t.Errorf("once the Hub is back, %s is served by %q", notes, app)
	}
}

func TestAnAppWithAnImageNamedLikeAnotherAppsContainerNeverGetsItsRequests(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	if r := install(admin, notesID); r.StatusCode != http.StatusCreated {
		t.Fatalf("install: %s %s", r.Status, r.Body)
	}
	// On a Core the platform always has the same name, so an App Author can
	// work out what any App's container is called.
	out, err := exec.Command("docker", "container", "ls", "--filter", "label=ollinone.instance="+hub.Project(),
		"--filter", "label=ollinone.app="+notesID, "--format", "{{.Names}}").Output()
	name := strings.TrimSpace(string(out))
	if err != nil || name == "" {
		t.Fatalf("finding the App's container: %v %q", err, out)
	}
	const otherID = "org.ollinone.fixture.other"
	harness.PublishToSource(t, source,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: func(m string) string {
			return strings.NewReplacer("id: "+notesID, "id: "+otherID, "address: notes", "address: other",
				"- name: web", "- name: "+name).Replace(m)
		}})
	if r := admin.Post("/api/v1/shop/refresh", nil); r.StatusCode/100 != 2 {
		t.Fatalf("refreshing the Shop: %s %s", r.Status, r.Body)
	}
	if r := install(admin, otherID); r.StatusCode != http.StatusCreated {
		t.Fatalf("install %s: %s %s", otherID, r.Status, r.Body)
	}

	c := hub.Client(t)
	notes, other := "https://notes."+harness.Domain, "https://other."+harness.Domain
	for _, app := range []string{notes, other} {
		if got := servedBy(c, app); got != app {
			t.Errorf("%s is served by %q", app, got)
		}
	}
	if r := admin.WithTimeout(time.Minute).Post("/api/v1/apps/"+notesID+"/stop", nil); r.StatusCode/100 != 2 {
		t.Fatalf("stopping the App: %s %s", r.Status, r.Body)
	}
	if app := servedBy(c, notes); app != "" {
		t.Errorf("while the App at %s is stopped, its address is served by the App at %s", notes, app)
	}
}
