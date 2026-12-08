//go:build integration

package integration

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type appUpdate struct {
	AppID   string
	Name    string
	From    string
	Version string
	Changes string
	Source  string
}

type appWithUpdates struct {
	Version  string
	State    string
	Health   string
	Update   *appUpdate
	Rollback *struct {
		Version string
		Backup  string
	}
}

// notesVersion makes the notes fixture a later version: with its own
// version and data version, a note of what changed, and a new setting
// MARK whose default shows which version runs.
func notesVersion(version, dataVersion, changes string) func(string) string {
	return func(m string) string {
		m = strings.Replace(m, "version: 1.0.0", "version: "+version, 1)
		m = strings.Replace(m, "dataVersion: 1", "dataVersion: "+dataVersion+"\nchanges: "+changes, 1)
		return strings.Replace(m, "settings:\n", "settings:\n  - key: MARK\n    label: Mark\n    type: string\n    default: v"+version+"\n", 1)
	}
}

func appUpdates(t *testing.T, admin *harness.Client) []appUpdate {
	t.Helper()
	r := admin.Get("/api/v1/apps/updates")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("listing updates: %s %s", r.Status, r.Body)
	}
	var out struct{ Updates []appUpdate }
	r.JSON(t, &out)
	return out.Updates
}

func appWithUpdatesOf(t *testing.T, admin *harness.Client, appID string) appWithUpdates {
	t.Helper()
	r := admin.Get("/api/v1/apps/" + appID)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("App status: %s %s", r.Status, r.Body)
	}
	var out struct{ App appWithUpdates }
	r.JSON(t, &out)
	return out.App
}

func updateApp(admin *harness.Client, appID, version string) *harness.Response {
	return admin.WithTimeout(5*time.Minute).Post("/api/v1/apps/"+appID+"/update", map[string]string{"version": version})
}

func rollBack(admin *harness.Client, appID string) *harness.Response {
	return admin.WithTimeout(5*time.Minute).Post("/api/v1/apps/"+appID+"/rollback", nil)
}

func refreshShop(t *testing.T, admin *harness.Client) {
	t.Helper()
	if r := admin.Post("/api/v1/shop/refresh", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("refreshing the Shop: %s %s", r.Status, r.Body)
	}
}

func TestAdminApprovesAnUpdateAndRollsItBack(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	c := hub.Client(t)
	writeNotesData(t, c, notesURL)
	before := readNotesData(t, c, notesURL)
	if u := appUpdates(t, admin); len(u) != 0 {
		t.Fatalf("updates for an App at its newest version: %+v", u)
	}

	// A new version is published: the Admin sees it, with its changes,
	// and nothing changes until they approve it.
	harness.PublishToSource(t, source, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: notesVersion("1.1.0", "2", "Notes can be pinned.")})
	refreshShop(t, admin)
	u := appUpdates(t, admin)
	if len(u) != 1 || u[0].AppID != notesID || u[0].From != "1.0.0" || u[0].Version != "1.1.0" ||
		u[0].Changes != "Notes can be pinned." || u[0].Source != "official" {
		t.Fatalf("updates = %+v", u)
	}
	if a := appWithUpdatesOf(t, admin, notesID); a.Version != "1.0.0" || a.Update == nil || a.Update.Version != "1.1.0" || a.Rollback != nil {
		t.Fatalf("App before approving = %+v", a)
	}
	if _, set := appEnv(t, c, notesURL, "MARK"); set {
		t.Fatal("the new version runs without the Admin approving it")
	}

	// Approval names the version the Admin saw.
	if r := updateApp(admin, notesID, "1.2.0"); r.StatusCode != http.StatusConflict {
		t.Fatalf("approving a version not on offer: %s %s", r.Status, r.Body)
	}
	r := updateApp(admin, notesID, "1.1.0")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("update: %s %s", r.Status, r.Body)
	}
	var updated struct {
		App    struct{ Version string }
		Backup string
	}
	r.JSON(t, &updated)
	if updated.App.Version != "1.1.0" || updated.Backup == "" {
		t.Fatalf("update answered %s", r.Body)
	}
	if mark, _ := appEnv(t, c, notesURL, "MARK"); mark != "v1.1.0" {
		t.Fatalf("after the update the App has MARK=%q, want the new version's default", mark)
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("the update changed App Data: %+v, want %+v", after, before)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	if a := appWithUpdatesOf(t, admin, notesID); a.Version != "1.1.0" || a.Update != nil ||
		a.Rollback == nil || a.Rollback.Version != "1.0.0" || a.Rollback.Backup != updated.Backup {
		t.Fatalf("App after the update = %+v", a)
	}
	if u := appUpdates(t, admin); len(u) != 0 {
		t.Fatalf("updates after updating: %+v", u)
	}
	backups := backupsOf(t, admin)
	if i := slices.IndexFunc(backups, func(b backupInfo) bool { return b.ID == updated.Backup }); i < 0 ||
		backups[i].Kind != "pre-update" || !slices.Equal(backups[i].Apps, []string{notesID}) {
		t.Fatalf("backups = %+v, want the pre-update backup of the App", backups)
	}

	// The new version misbehaves; rolling back brings the old version
	// back on the App Data as it was just before the update.
	changeNotesData(t, c, notesURL)
	r = rollBack(admin, notesID)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("rollback: %s %s", r.Status, r.Body)
	}
	if _, set := appEnv(t, c, notesURL, "MARK"); set {
		t.Fatal("after the rollback the new version still runs")
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("after the rollback the App finds %+v, want %+v", after, before)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	if a := appWithUpdatesOf(t, admin, notesID); a.Version != "1.0.0" || a.Rollback != nil || a.Update == nil {
		t.Fatalf("App after the rollback = %+v", a)
	}
	if r := rollBack(admin, notesID); r.StatusCode != http.StatusConflict {
		t.Fatalf("rolling back twice: %s %s", r.Status, r.Body)
	}

	// Only Admins see and apply updates.
	user := invite(t, hub, admin, "bea", "correct horse battery staple")
	for _, r := range []*harness.Response{
		user.Get("/api/v1/apps/updates"),
		updateApp(user, notesID, "1.1.0"),
		rollBack(user, notesID),
	} {
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("a User reached updates: %s %s", r.Status, r.Body)
		}
	}
}

func TestAnUpdateThatFailsToStartIsRolledBack(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source), harness.WithEnv("OLLINONE_APP_START_TIMEOUT", "20s"))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	c := hub.Client(t)
	writeNotesData(t, c, notesURL)
	original := readNotesData(t, c, notesURL)

	harness.PublishToSource(t, source, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: notesVersion("1.1.0", "2", "Works.")})
	refreshShop(t, admin)
	if r := updateApp(admin, notesID, "1.1.0"); r.StatusCode != http.StatusOK {
		t.Fatalf("update: %s %s", r.Status, r.Body)
	}
	changeNotesData(t, c, notesURL)
	before := readNotesData(t, c, notesURL)

	// This version writes a note, then crashes at every start.
	harness.PublishToSource(t, source, harness.FixtureApp{Name: "notes", Variant: harness.FixtureCrash,
		Edit: notesVersion("1.2.0", "3", "Crashes.")})
	refreshShop(t, admin)
	r := updateApp(admin, notesID, "1.2.0")
	if r.StatusCode != http.StatusBadGateway || !strings.Contains(string(r.Body), "update_failed") {
		t.Fatalf("a failing update answered %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	if mark, _ := appEnv(t, c, notesURL, "MARK"); mark != "v1.1.0" {
		t.Fatalf("after the failed update the App has MARK=%q, want 1.1.0's", mark)
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("after the failed update the App finds %+v, want %+v", after, before)
	}

	// The earlier update can still be rolled back.
	if a := appWithUpdatesOf(t, admin, notesID); a.Version != "1.1.0" || a.Rollback == nil || a.Rollback.Version != "1.0.0" {
		t.Fatalf("App after a failed update = %+v", a)
	}
	if r := rollBack(admin, notesID); r.StatusCode != http.StatusOK {
		t.Fatalf("rolling back the earlier update: %s %s", r.Status, r.Body)
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, original) {
		t.Fatalf("after the rollback the App finds %+v, want %+v", after, original)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
}

func TestOfficialAppsGetOnlyOfficialVersionsAndOldVersionsNeverRunOnNewerData(t *testing.T) {
	t.Parallel()
	official := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	community := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: notesVersion("1.1.0", "2", "Not reviewed yet.")})
	hub := harness.Start(t, harness.WithOfficialSource(official), harness.WithCommunitySource(community))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)

	// The Community Source's newer version is not reviewed: not offered.
	if u := appUpdates(t, admin); len(u) != 0 {
		t.Fatalf("an Official App is offered an unreviewed version: %+v", u)
	}
	if r := updateApp(admin, notesID, "1.1.0"); r.StatusCode != http.StatusConflict {
		t.Fatalf("updating to an unreviewed version: %s %s", r.Status, r.Body)
	}

	// Reviewed, it is offered; once applied, its App Data is at data
	// version 2.
	harness.PublishToSource(t, official, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: notesVersion("1.1.0", "2", "Reviewed.")})
	refreshShop(t, admin)
	if u := appUpdates(t, admin); len(u) != 1 || u[0].Changes != "Reviewed." {
		t.Fatalf("updates = %+v", u)
	}
	if r := updateApp(admin, notesID, "1.1.0"); r.StatusCode != http.StatusOK {
		t.Fatalf("update: %s %s", r.Status, r.Body)
	}

	// Uninstalled with its App Data kept, the App cannot come back as
	// the older version, which cannot read that data.
	if r := uninstall(admin, notesID, nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall: %s %s", r.Status, r.Body)
	}
	harness.PublishToSource(t, official, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	refreshShop(t, admin)
	if r := install(admin, notesID); r.StatusCode != http.StatusConflict || !strings.Contains(string(r.Body), "data_too_new") {
		t.Fatalf("installing an older version on newer App Data: %s %s", r.Status, r.Body)
	}
	if apps := installedApps(t, admin); len(apps) != 0 {
		t.Fatalf("the refused install left %+v", apps)
	}
}
