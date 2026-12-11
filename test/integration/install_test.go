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

const notesID = "org.ollinone.fixture.notes"

type shopApp struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Source    string `json:"source"`
	Installed bool   `json:"installed"`
	KeptData  bool   `json:"keptData"`
}

type installedApp struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// signedInAdmin sets up a Hub's first Admin, with the second factor every
// Admin needs, and returns a client signed in as them.
func signedInAdmin(t *testing.T, hub *harness.Hub) *harness.Client {
	t.Helper()
	return setUpAdminWithSecondFactor(t, hub, "ana").client
}

func shop(t *testing.T, c *harness.Client) []shopApp {
	t.Helper()
	r := c.Get("/api/v1/shop")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("shop: %s %s", r.Status, r.Body)
	}
	var out struct{ Apps []shopApp }
	r.JSON(t, &out)
	return out.Apps
}

func install(c *harness.Client, appID string) *harness.Response {
	return c.WithTimeout(5*time.Minute).Post("/api/v1/apps", map[string]string{"appId": appID})
}

func installedApps(t *testing.T, c *harness.Client) []installedApp {
	t.Helper()
	r := c.Get("/api/v1/apps")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("apps: %s %s", r.Status, r.Body)
	}
	var out struct{ Apps []installedApp }
	r.JSON(t, &out)
	return out.Apps
}

func TestAdminInstallsAnAppFromTheShop(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)

	apps := shop(t, admin)
	if len(apps) != 1 || apps[0].ID != notesID || apps[0].Source != "official" || apps[0].Installed {
		t.Fatalf("shop = %+v, want the fixture App from the Official Source, not installed", apps)
	}

	r := install(admin, notesID)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("install: %s %s", r.Status, r.Body)
	}
	var got struct{ App installedApp }
	r.JSON(t, &got)
	const wantURL = "https://notes." + harness.Domain
	if got.App.URL != wantURL {
		t.Fatalf("App address = %q, want %q", got.App.URL, wantURL)
	}
	if apps := installedApps(t, admin); len(apps) != 1 || apps[0].ID != notesID {
		t.Fatalf("installed Apps = %+v", apps)
	}
	if apps := shop(t, admin); !apps[0].Installed {
		t.Fatalf("shop after install = %+v, want it marked installed", apps)
	}

	// The App answers at its own address through the Tunnel, and keeps
	// data in the database the Hub made for it.
	app := hub.Client(t)
	if r := app.DoURL(http.MethodPost, wantURL+"/notes", map[string]string{"text": "milk"}); r.StatusCode != http.StatusCreated {
		t.Fatalf("adding a note: %s %s", r.Status, r.Body)
	}
	var notes struct{ Notes []string }
	app.DoURL(http.MethodGet, wantURL+"/notes", nil).JSON(t, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0] != "milk" {
		t.Fatalf("notes = %v", notes.Notes)
	}
	var who struct{ Database, User, AppURL string }
	app.DoURL(http.MethodGet, wantURL+"/whoami", nil).JSON(t, &who)
	if who.Database == "" || who.Database == "hub" || who.User == "hub" {
		t.Fatalf("the App is connected as %+v, want its own database and role", who)
	}
	if who.AppURL != wantURL {
		t.Fatalf("the App was told its address is %q", who.AppURL)
	}
	// No certificate to trust: the App's server discovers the issuer
	// inside the Core, over plain HTTP.
	if v, set := appEnv(t, app, wantURL, "OLLINONE_HUB_CA"); set {
		t.Fatalf("the App was handed a Hub certificate: %q", v)
	}
	if v, _ := appEnv(t, app, wantURL, "OLLINONE_OIDC_DISCOVERY_URL"); !strings.HasPrefix(v, "http://") {
		t.Fatalf("the App discovers the issuer at %q, want a plain-HTTP address inside the Core", v)
	}

	if r := install(admin, notesID); r.StatusCode != http.StatusConflict || errorCode(t, r) != "already_installed" {
		t.Fatalf("installing twice: %s %s", r.Status, r.Body)
	}
}

type sandbox struct {
	Addrs        []string
	UID          int
	CapEff       string
	CapBnd       string
	NoNewPrivs   bool
	RootWritable bool
}

type reach struct{ Reachable bool }

func TestAppsRunIsolatedAndOnlyBehindCaddy(t *testing.T) {
	t.Parallel()
	other := func(m string) string {
		m = strings.Replace(m, "id: "+notesID, "id: org.ollinone.fixture.other", 1)
		return strings.Replace(m, "address: notes", "address: other", 1)
	}
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: other},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: func(m string) string {
			return strings.Replace(m, "id: "+notesID, "id: org.ollinone.fixture.clash", 1)
		}})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	for _, id := range []string{notesID, "org.ollinone.fixture.other"} {
		if r := install(admin, id); r.StatusCode != http.StatusCreated {
			t.Fatalf("install %s: %s %s", id, r.Status, r.Body)
		}
	}
	// Each App picks its own address; a second App asking for a taken one
	// is refused.
	if r := install(admin, "org.ollinone.fixture.clash"); r.StatusCode != http.StatusConflict || errorCode(t, r) != "address_taken" {
		t.Fatalf("installing an App whose address is taken: %s %s", r.Status, r.Body)
	}
	c := hub.Client(t)
	notes, otherURL := "https://notes."+harness.Domain, "https://other."+harness.Domain

	var box sandbox
	c.DoURL(http.MethodGet, notes+"/sandbox", nil).JSON(t, &box)
	if box.UID == 0 {
		t.Error("the App runs as root")
	}
	if box.CapEff != "0000000000000000" || box.CapBnd != "0000000000000000" {
		t.Errorf("the App has capabilities: effective %s, bounding %s", box.CapEff, box.CapBnd)
	}
	if !box.NoNewPrivs {
		t.Error("the App may gain new privileges")
	}
	if box.RootWritable {
		t.Error("the App's root file system is writable")
	}

	var otherBox sandbox
	c.DoURL(http.MethodGet, otherURL+"/sandbox", nil).JSON(t, &otherBox)
	if len(otherBox.Addrs) == 0 {
		t.Fatal("the other App reports no addresses")
	}
	canReach := func(addr string) bool {
		var r reach
		c.DoURL(http.MethodGet, notes+"/reach?addr="+addr, nil).JSON(t, &r)
		return r.Reachable
	}
	if !canReach("postgres:5432") {
		t.Error("the App cannot reach its database server")
	}
	if canReach("hub:8080") {
		t.Error("the App can reach the Hub directly, not through Caddy")
	}
	for _, ip := range otherBox.Addrs {
		if canReach(ip + ":8080") {
			t.Errorf("the App can reach another App directly at %s", ip)
		}
	}

	// Its credentials open only its own database.
	var otherDB struct{ Database string }
	c.DoURL(http.MethodGet, otherURL+"/whoami", nil).JSON(t, &otherDB)
	for _, db := range []string{"hub", "postgres", "template1", otherDB.Database} {
		var res struct{ OK bool }
		c.DoURL(http.MethodGet, notes+"/connect?database="+db, nil).JSON(t, &res)
		if res.OK {
			t.Errorf("the App's credentials open the %s database", db)
		}
	}
	// Nor can it sign in as the Hub, even knowing the Hub's password.
	var asHub struct{ OK bool }
	c.DoURL(http.MethodGet, notes+"/connect?database=hub&user=hub&password=hub", nil).JSON(t, &asHub)
	if asHub.OK {
		t.Error("the App can sign in to PostgreSQL as the Hub")
	}

	// No App container publishes a port on the machine: Caddy is the only
	// way in.
	out, err := exec.Command("docker", "container", "ls", "--all", "--filter", "label=ollinone.instance="+hub.Project(),
		"--filter", "label=ollinone.app", "--format", "{{.Names}} {{.Ports}}").Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("App containers on the machine: %q, want two", out)
	}
	for _, l := range lines {
		if strings.Contains(l, "->") {
			t.Errorf("an App container publishes a port: %s", l)
		}
	}
}

func TestInstallRefusesAPackageThatFailsTheChecker(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK,
		Edit: func(m string) string {
			return strings.Replace(m, "license: AGPL-3.0-only", "license: LicenseRef-Proprietary", 1)
		}})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)

	r := install(admin, notesID)
	if r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "package_refused" {
		t.Fatalf("install: %s %s", r.Status, r.Body)
	}
	if !strings.Contains(string(r.Body), "license") {
		t.Fatalf("the refusal does not say what failed: %s", r.Body)
	}
	if apps := installedApps(t, admin); len(apps) != 0 {
		t.Fatalf("installed Apps = %+v", apps)
	}
	if r := install(admin, "org.example.unlisted"); r.StatusCode != http.StatusNotFound || errorCode(t, r) != "not_in_shop" {
		t.Fatalf("installing an App no Source lists: %s %s", r.Status, r.Body)
	}
}

func TestAFailedInstallLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	// The crashing build writes a note into its new database, then exits
	// before it passes its health check.
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureCrash})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)

	r := install(admin, notesID)
	if r.StatusCode != http.StatusBadGateway || errorCode(t, r) != "install_failed" {
		t.Fatalf("installing an App that crashes: %s %s", r.Status, r.Body)
	}
	if apps := installedApps(t, admin); len(apps) != 0 {
		t.Fatalf("installed Apps after a failed install = %+v", apps)
	}
	if apps := shop(t, admin); apps[0].Installed {
		t.Fatalf("the Shop shows the App installed after a failed install")
	}
	out, err := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "label=ollinone.instance="+hub.Project(),
		"--filter", "label=ollinone.app").Output()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("App containers left on the machine: %q (%v)", out, err)
	}
	out, err = exec.Command("docker", "network", "ls", "--quiet", "--filter", "label=ollinone.instance="+hub.Project()).Output()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("App networks left on the machine: %q (%v)", out, err)
	}
	// Nor is the App's address routed: Caddy no longer serves it.
	probe := &http.Client{Transport: hub.Transport(), Timeout: 10 * time.Second}
	if resp, err := probe.Get("https://notes." + harness.Domain + "/healthz"); err == nil {
		resp.Body.Close()
		if resp.StatusCode < 300 {
			t.Fatalf("the failed App's address still answers: %s", resp.Status)
		}
	}

	// Nor is it a client of the Hub's OpenID Connect Provider any more.
	q := url.Values{"client_id": {notesID}, "redirect_uri": {"https://notes." + harness.Domain + "/auth/callback"},
		"response_type": {"code"}, "scope": {"openid"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
		"code_challenge_method": {"S256"}}
	if r := admin.Get("/oidc/authorize?" + q.Encode()); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("the failed App can still start a sign-in: %s, Location %q", r.Status, r.Header.Get("Location"))
	}

	// A fixed version installs cleanly: same name, same address, and a new
	// empty database where the crashed one wrote its note.
	harness.PublishToSource(t, source, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	if r := admin.Post("/api/v1/shop/refresh", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("refreshing the Shop: %s %s", r.Status, r.Body)
	}
	if r := install(admin, notesID); r.StatusCode != http.StatusCreated {
		t.Fatalf("installing the fixed App: %s %s", r.Status, r.Body)
	}
	var notes struct{ Notes []string }
	hub.Client(t).DoURL(http.MethodGet, "https://notes."+harness.Domain+"/notes", nil).JSON(t, &notes)
	if len(notes.Notes) != 0 {
		t.Fatalf("the reinstalled App found %v: the failed install's database was kept", notes.Notes)
	}
}

// Two valid ids that differ only in punctuation, one with an image whose
// name leaves no room in a DNS label for the rest, are still two Apps:
// each gets its own containers, network and route, and Caddy finds both.
func TestAppsWithSimilarAndLongNamesRunSideBySide(t *testing.T) {
	t.Parallel()
	const otherID = "org.ollinone.fixture-notes"
	longImage := "web-" + strings.Repeat("x", 59)
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: func(m string) string {
			m = strings.Replace(m, "id: "+notesID, "id: "+otherID, 1)
			m = strings.Replace(m, "- name: web\n", "- name: "+longImage+"\n", 1)
			return strings.Replace(m, "address: notes", "address: other", 1)
		}})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	for _, id := range []string{notesID, otherID} {
		if r := install(admin, id); r.StatusCode != http.StatusCreated {
			t.Fatalf("installing %s: %s %s", id, r.Status, r.Body)
		}
	}
	c := hub.Client(t)
	for _, address := range []string{"notes", "other"} {
		u := "https://" + address + "." + harness.Domain
		if r := c.DoURL(http.MethodPost, u+"/notes", map[string]string{"text": address}); r.StatusCode != http.StatusCreated {
			t.Fatalf("adding a note at %s: %s %s", u, r.Status, r.Body)
		}
	}
	for _, address := range []string{"notes", "other"} {
		var notes struct{ Notes []string }
		c.DoURL(http.MethodGet, "https://"+address+"."+harness.Domain+"/notes", nil).JSON(t, &notes)
		if len(notes.Notes) != 1 || notes.Notes[0] != address {
			t.Fatalf("notes at %s = %v, want only its own", address, notes.Notes)
		}
	}
}
