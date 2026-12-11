//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"os"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type launcherApp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Icon string `json:"icon"`
}

// launcher returns the Apps on c's launcher, as its home screen lists them.
func launcher(t *testing.T, c *harness.Client) []launcherApp {
	t.Helper()
	r := c.Get("/api/v1/apps")
	wantStatus(t, "listing the launcher's Apps", r, http.StatusOK)
	var out struct{ Apps []launcherApp }
	r.JSON(t, &out)
	return out.Apps
}

func TestTheLauncherShowsTheIconOfEachAppAUserMayOpen(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	wantStatus(t, "install", install(admin, notesID), http.StatusCreated)
	bo := invite(t, hub, admin, "bo", "bo's long password")

	// Any User the App is open to sees its name, address and icon, the
	// image its App Package names.
	apps := launcher(t, bo)
	if len(apps) != 1 || apps[0].ID != notesID || apps[0].URL != notesURL || apps[0].Name == "" || apps[0].Icon == "" {
		t.Fatalf("bo's launcher = %+v, want the fixture App with its name, address and icon", apps)
	}
	icon := apps[0].Icon
	want, err := os.ReadFile("../fixtures/apps/notes/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	r := bo.Get(icon)
	wantStatus(t, "bo fetching the App's icon", r, http.StatusOK)
	if r.Header.Get("Content-Type") != "image/png" || !bytes.Equal(r.Body, want) {
		t.Fatalf("the icon is %s, %d bytes, want the package's icon.png", r.Header.Get("Content-Type"), len(r.Body))
	}

	// Nobody signed out gets it, and a User the App is restricted from
	// gets neither the App nor its icon.
	wantStatus(t, "fetching the icon signed out", hub.Client(t).Get(icon), http.StatusUnauthorized)
	restrict(t, admin, restriction{Restricted: true, Users: []string{"ana"}})
	if apps := launcher(t, bo); len(apps) != 0 {
		t.Fatalf("bo's launcher after the restriction = %+v, want empty", apps)
	}
	wantError(t, "bo fetching a restricted App's icon", bo.Get(icon), http.StatusNotFound, "not_installed")
	wantStatus(t, "ana fetching the icon", admin.Get(icon), http.StatusOK)
	wantError(t, "an icon of an App that is not installed", bo.Get("/api/v1/apps/org.example.none/icon"),
		http.StatusNotFound, "not_installed")
}
