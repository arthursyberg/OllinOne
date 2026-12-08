//go:build integration

package integration

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

const notesRestriction = "/api/v1/apps/" + notesID + "/restriction"

type restriction struct {
	Restricted bool     `json:"restricted"`
	Users      []string `json:"users"`
}

func restrict(t *testing.T, admin *harness.Client, r restriction) restriction {
	t.Helper()
	resp := admin.Do(http.MethodPut, notesRestriction, r)
	wantStatus(t, "setting who may open the App", resp, http.StatusOK)
	var got restriction
	resp.JSON(t, &got)
	return got
}

// seesNotes says whether the App is on c's home screen.
func seesNotes(t *testing.T, c *harness.Client) bool {
	t.Helper()
	return slices.ContainsFunc(installedApps(t, c), func(a installedApp) bool { return a.ID == notesID })
}

func TestAnAdminRestrictsAnAppToChosenUsers(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	wantStatus(t, "install", install(admin, notesID), http.StatusCreated)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	cy := invite(t, hub, admin, "cy", "cy's long password")

	// By default every User sees the App and signs in to it.
	var got restriction
	r := admin.Get(notesRestriction)
	wantStatus(t, "reading who may open the App", r, http.StatusOK)
	r.JSON(t, &got)
	if got.Restricted || len(got.Users) != 0 {
		t.Fatalf("a new App's restriction is %+v, want open to everyone", got)
	}
	if !seesNotes(t, bo) {
		t.Fatal("bo does not see the App before any restriction")
	}
	if who := continueToApp(t, bo, openApp(t, bo)); who.Username != "bo" {
		t.Fatalf("the App sees %+v, want bo", who)
	}

	// Only Admins choose who may open an App, and only Users the Hub has.
	wantError(t, "a User restricting an App", bo.Do(http.MethodPut, notesRestriction, restriction{Restricted: true, Users: []string{"bo"}}),
		http.StatusForbidden, "admin_only")
	wantError(t, "restricting to an unknown User", admin.Do(http.MethodPut, notesRestriction, restriction{Restricted: true, Users: []string{"cy", "zed"}}),
		http.StatusUnprocessableEntity, "unknown_user")
	wantError(t, "restricting an App that is not installed", admin.Do(http.MethodPut, "/api/v1/apps/org.example.none/restriction", restriction{Restricted: true}),
		http.StatusNotFound, "not_installed")
	if !seesNotes(t, bo) {
		t.Fatal("a refused restriction hid the App from bo")
	}

	got = restrict(t, admin, restriction{Restricted: true, Users: []string{"cy", "ana"}})
	if !got.Restricted || strings.Join(got.Users, ",") != "ana,cy" {
		t.Fatalf("restriction = %+v, want ana and cy", got)
	}

	// bo no longer sees the App; those chosen still do, and the Admin's
	// list of installed Apps still has it.
	if seesNotes(t, bo) {
		t.Fatal("bo still sees the App after being restricted out")
	}
	if !seesNotes(t, cy) || !seesNotes(t, admin) {
		t.Fatal("a chosen User no longer sees the App")
	}
	wantError(t, "a User listing every App", bo.Get("/api/v1/apps?all=true"), http.StatusForbidden, "admin_only")
	r = admin.Get("/api/v1/apps?all=true")
	wantStatus(t, "the Admin listing every App", r, http.StatusOK)
	var all struct{ Apps []installedApp }
	r.JSON(t, &all)
	if len(all.Apps) != 1 || all.Apps[0].ID != notesID {
		t.Fatalf("every installed App: %+v", all.Apps)
	}

	// What the App already holds for bo stops working at once.
	r = bo.DoURL(http.MethodGet, notesURL+"/me", nil)
	var who appUser
	r.JSON(t, &who)
	if who.UserinfoUsername != "" || who.UserinfoError == "" {
		t.Fatalf("the App still reaches bo's userinfo after the restriction: %s %s", r.Status, r.Body)
	}

	// bo is refused at sign-in, before reaching the App.
	request := openApp(t, bo)
	wantError(t, "bo signing in to the App", bo.Post("/api/v1/app-sign-in", map[string]string{"request": request}),
		http.StatusForbidden, "app_not_allowed")
	// The chosen sign in as before.
	if who := continueToApp(t, cy, openApp(t, cy)); who.Username != "cy" || who.UserinfoUsername != "cy" {
		t.Fatalf("the App sees %+v, want cy", who)
	}

	// Lifting the restriction opens the App to everyone again.
	got = restrict(t, admin, restriction{Restricted: false, Users: []string{"cy"}})
	if got.Restricted || len(got.Users) != 0 {
		t.Fatalf("restriction after lifting = %+v", got)
	}
	if !seesNotes(t, bo) {
		t.Fatal("bo does not see the App after the restriction was lifted")
	}
	if who := continueToApp(t, bo, openApp(t, bo)); who.Username != "bo" {
		t.Fatalf("the App sees %+v, want bo", who)
	}
}

func TestARestrictionStaysWithAppDataUntilPurged(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	restrict(t, admin, restriction{Restricted: true, Users: []string{"ana"}})

	// Uninstalled with its App Data kept, then installed again, the App is
	// still restricted.
	wantStatus(t, "Uninstall", uninstall(admin, notesID, nil), http.StatusNoContent)
	installNotes(t, admin, notesID)
	if seesNotes(t, bo) {
		t.Fatal("bo sees the App after it was installed again")
	}

	// Purged, it starts over open to every User.
	wantStatus(t, "Uninstall and Purge", uninstall(admin, notesID, map[string]any{"purge": true, "confirm": "Fixture Notes"}),
		http.StatusNoContent)
	installNotes(t, admin, notesID)
	if !seesNotes(t, bo) {
		t.Fatal("bo does not see the App installed after a Purge")
	}
}
