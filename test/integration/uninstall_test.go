//go:build integration

package integration

import (
	"net/http"
	neturl "net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type keptData struct {
	AppID         string
	Name          string
	UninstalledAt *time.Time
	Bytes         *int64
}

func keptDataOf(t *testing.T, c *harness.Client) []keptData {
	t.Helper()
	r := c.Get("/api/v1/kept-data")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("listing kept App Data: %s %s", r.Status, r.Body)
	}
	var out struct{ KeptData []keptData }
	r.JSON(t, &out)
	return out.KeptData
}

func uninstall(c *harness.Client, appID string, body any) *harness.Response {
	return c.WithTimeout(2*time.Minute).Do(http.MethodDelete, "/api/v1/apps/"+appID, body)
}

func purgeKept(c *harness.Client, appID, confirm string) *harness.Response {
	return c.WithTimeout(2*time.Minute).Post("/api/v1/kept-data/"+appID+"/purge", map[string]string{"confirm": confirm})
}

// notesApp is the notes fixture's data as seen through its route: its
// notes, a Redis key, a file and its generated secret.
type notesApp struct {
	notes            []string
	redis, file, key string
}

func writeNotesData(t *testing.T, c *harness.Client, url string) {
	t.Helper()
	for _, r := range []*harness.Response{
		c.DoURL(http.MethodPost, url+"/notes", map[string]string{"text": "milk"}),
		c.DoURL(http.MethodPut, url+"/redis?key=k&value=kept", nil),
		c.DoURL(http.MethodPut, url+"/files?name=a.txt", "kept file"),
	} {
		if r.StatusCode >= 300 {
			t.Fatalf("writing App Data: %s %s", r.Status, r.Body)
		}
	}
}

func readNotesData(t *testing.T, c *harness.Client, url string) notesApp {
	t.Helper()
	var out notesApp
	var notes struct{ Notes []string }
	c.DoURL(http.MethodGet, url+"/notes", nil).JSON(t, &notes)
	out.notes = notes.Notes
	var v struct{ Value string }
	if r := c.DoURL(http.MethodGet, url+"/redis?key=k", nil); r.StatusCode == http.StatusOK {
		r.JSON(t, &v)
	}
	out.redis = v.Value
	if r := c.DoURL(http.MethodGet, url+"/files?name=a.txt", nil); r.StatusCode == http.StatusOK {
		out.file = string(r.Body)
	}
	out.key, _ = appEnv(t, c, url, "OLLINONE_SECRET_COOKIE_KEY")
	return out
}

func appVolumes(t *testing.T, hub *harness.Hub) string {
	t.Helper()
	out, err := exec.Command("docker", "volume", "ls", "--quiet", "--filter", "label=ollinone.app="+notesID,
		"--filter", "label=ollinone.instance="+hub.Project()).Output()
	if err != nil {
		t.Fatalf("listing volumes: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// opensWith reports whether the App at url can open a PostgreSQL database
// with these credentials, as one holding another App's leaked
// credentials would try.
func opensWith(t *testing.T, c *harness.Client, url string, creds map[string]string) bool {
	t.Helper()
	var res struct {
		OK    bool
		Error string
	}
	c.DoURL(http.MethodGet, url+"/connect?database="+creds["DATABASE"]+"&user="+creds["USER"]+"&password="+creds["PASSWORD"], nil).JSON(t, &res)
	return res.OK
}

func TestUninstallKeepsAppDataAndReinstallPicksItUp(t *testing.T) {
	t.Parallel()
	const otherID = "org.ollinone.fixture.other"
	other := func(m string) string {
		m = strings.Replace(m, "id: "+notesID, "id: "+otherID, 1)
		return strings.Replace(m, "address: notes", "address: other", 1)
	}
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: other})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	installNotes(t, admin, otherID)
	c := hub.Client(t)
	url, otherURL := "https://notes."+harness.DefaultHost, "https://other."+harness.DefaultHost
	writeNotesData(t, c, url)
	before := readNotesData(t, c, url)
	// The App's sign-in client is registered: the Hub would sign a User
	// into it.
	signIn := url + "/auth/callback"
	authorize := func() *harness.Response {
		q := neturl.Values{"client_id": {notesID}, "redirect_uri": {signIn}, "response_type": {"code"},
			"scope": {"openid"}, "state": {"st"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
			"code_challenge_method": {"S256"}}
		return admin.Get("/oidc/authorize?" + q.Encode())
	}
	if r := authorize(); r.StatusCode >= 400 {
		t.Fatalf("authorizing the installed App: %s %s", r.Status, r.Body)
	}
	creds := map[string]string{}
	for _, k := range []string{"DATABASE", "USER", "PASSWORD"} {
		creds[k], _ = appEnv(t, c, url, "OLLINONE_POSTGRES_MAIN_"+k)
	}
	if !opensWith(t, c, otherURL, creds) {
		t.Fatal("another App cannot use the notes App's credentials even while it is installed: the check below would prove nothing")
	}

	if r := uninstall(admin, notesID, nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall: %s %s", r.Status, r.Body)
	}

	// The App is gone: no record, no containers, no route.
	if apps := installedApps(t, admin); len(apps) != 1 || apps[0].ID != otherID {
		t.Fatalf("installed Apps after Uninstall = %+v", apps)
	}
	out, err := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "label=ollinone.instance="+hub.Project(),
		"--filter", "label=ollinone.app="+notesID).Output()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("App containers left after Uninstall: %q (%v)", out, err)
	}
	if appAnswers(t, hub, url+"/healthz") {
		t.Fatal("the Uninstalled App's address still answers")
	}
	// Nor does it have a sign-in client any more.
	if r := authorize(); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("authorizing the Uninstalled App: %s, Location %q", r.Status, r.Header.Get("Location"))
	}
	if r := uninstall(admin, notesID, nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("Uninstalling it again: %s %s", r.Status, r.Body)
	}

	// Its App Data is kept, listed with its size, and shut: its
	// credentials open nothing while it is Uninstalled.
	kept := keptDataOf(t, admin)
	if len(kept) != 1 || kept[0].AppID != notesID || kept[0].Name != "Fixture Notes" || kept[0].Bytes == nil || *kept[0].Bytes <= 0 || kept[0].UninstalledAt == nil {
		t.Fatalf("kept App Data = %+v", kept)
	}
	if appVolumes(t, hub) == "" {
		t.Fatal("Uninstall removed the App's file storage")
	}
	for _, a := range shop(t, admin) {
		if a.ID == notesID && (a.Installed || !a.KeptData) {
			t.Fatalf("the Shop shows %+v, want not installed with kept App Data", a)
		}
	}
	if opensWith(t, c, otherURL, creds) {
		t.Fatal("the Uninstalled App's credentials still open its database")
	}

	// Installing the same App again picks everything back up.
	installNotes(t, admin, notesID)
	after := readNotesData(t, c, url)
	if len(after.notes) != 1 || after.notes[0] != "milk" || after.redis != "kept" || !strings.Contains(after.file, "kept file") || after.key != before.key {
		t.Fatalf("after reinstalling the App finds %+v, want %+v", after, before)
	}
	if pw, _ := appEnv(t, c, url, "OLLINONE_POSTGRES_MAIN_PASSWORD"); pw != creds["PASSWORD"] {
		t.Error("the reinstalled App got a new database password")
	}
	if kept := keptDataOf(t, admin); len(kept) != 0 {
		t.Fatalf("kept App Data listed while the App is installed: %+v", kept)
	}

	// An installed App's data cannot be Purged.
	if r := purgeKept(admin, notesID, "Fixture Notes"); r.StatusCode != http.StatusConflict || errorCode(t, r) != "installed" {
		t.Fatalf("Purging an installed App: %s %s", r.Status, r.Body)
	}

	// Later: Uninstall again, then Purge, which needs the App's name.
	if r := uninstall(admin, notesID, map[string]any{}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall: %s %s", r.Status, r.Body)
	}
	if r := purgeKept(admin, notesID, "notes?"); r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "confirmation_needed" {
		t.Fatalf("Purging without typing the name: %s %s", r.Status, r.Body)
	}
	if kept := keptDataOf(t, admin); len(kept) != 1 {
		t.Fatalf("an unconfirmed Purge destroyed App Data: %+v", kept)
	}
	if r := purgeKept(admin, notesID, "Fixture Notes"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Purge: %s %s", r.Status, r.Body)
	}
	assertPurged(t, hub, admin)

	// A fresh install starts empty, with new secrets.
	installNotes(t, admin, notesID)
	fresh := readNotesData(t, c, url)
	if len(fresh.notes) != 0 || fresh.redis != "" || fresh.file != "" || fresh.key == before.key {
		t.Fatalf("after Purge a new install finds %+v", fresh)
	}
}

func TestUninstallCanPurgeAtTheSameTime(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	writeNotesData(t, hub.Client(t), "https://notes."+harness.DefaultHost)

	// Purge needs the App's name typed back; without it nothing happens.
	if r := uninstall(admin, notesID, map[string]any{"purge": true}); r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "confirmation_needed" {
		t.Fatalf("Uninstall and Purge without confirming: %s %s", r.Status, r.Body)
	}
	if apps := installedApps(t, admin); len(apps) != 1 {
		t.Fatalf("an unconfirmed Uninstall and Purge removed the App: %+v", apps)
	}
	if r := uninstall(admin, notesID, map[string]any{"purge": true, "confirm": "Fixture Notes"}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall and Purge: %s %s", r.Status, r.Body)
	}
	if apps := installedApps(t, admin); len(apps) != 0 {
		t.Fatalf("installed Apps = %+v", apps)
	}
	assertPurged(t, hub, admin)
	installNotes(t, admin, notesID)
	if fresh := readNotesData(t, hub.Client(t), "https://notes."+harness.DefaultHost); len(fresh.notes) != 0 || fresh.file != "" {
		t.Fatalf("after Uninstall and Purge a new install finds %+v", fresh)
	}
	if r := uninstall(admin, notesID, nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall: %s %s", r.Status, r.Body)
	}
	if r := purgeKept(admin, notesID, "Fixture Notes"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Purge: %s %s", r.Status, r.Body)
	}
	if r := purgeKept(admin, notesID, "Fixture Notes"); r.StatusCode != http.StatusNotFound || errorCode(t, r) != "no_kept_data" {
		t.Fatalf("Purging again: %s %s", r.Status, r.Body)
	}
}

// assertPurged checks the notes App's App Data is no longer listed and its
// file storage is gone; a new install then shows its databases and
// secrets are gone too.
func assertPurged(t *testing.T, hub *harness.Hub, admin *harness.Client) {
	t.Helper()
	if kept := keptDataOf(t, admin); len(kept) != 0 {
		t.Fatalf("kept App Data after Purge = %+v", kept)
	}
	if v := appVolumes(t, hub); v != "" {
		t.Fatalf("volumes left after Purge: %s", v)
	}
}
