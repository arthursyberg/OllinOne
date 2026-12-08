//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// appStatus is what an Admin sees of an installed App.
type appStatus struct {
	ID        string
	Name      string
	URL       string
	State     string
	Health    string
	Restarts  int
	DataBytes int64
}

type alert struct {
	Kind     string
	Subject  string
	Message  string
	RaisedAt time.Time
}

type logLine struct {
	Container string
	Stream    string
	Time      time.Time
	Text      string
}

const notesURL = "https://notes." + harness.DefaultHost

// fastChecks makes the Hub check App health and disk space every second,
// so tests see Alerts come and go quickly.
var fastChecks = harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s")

func appStatusOf(t *testing.T, c *harness.Client, appID string) appStatus {
	t.Helper()
	r := c.Get("/api/v1/apps/" + appID)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("App status: %s %s", r.Status, r.Body)
	}
	var out struct{ App appStatus }
	r.JSON(t, &out)
	return out.App
}

func alerts(t *testing.T, c *harness.Client) []alert {
	t.Helper()
	r := c.Get("/api/v1/alerts")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("alerts: %s %s", r.Status, r.Body)
	}
	var out struct{ Alerts []alert }
	r.JSON(t, &out)
	return out.Alerts
}

func findAlert(list []alert, kind, subject string) (alert, bool) {
	for _, a := range list {
		if a.Kind == kind && a.Subject == subject {
			return a, true
		}
	}
	return alert{}, false
}

// eventually retries check until it returns "" or the time is up, then
// fails with its last answer.
func eventually(t *testing.T, within time.Duration, what string, check func() string) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		problem := check()
		if problem == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: still %s after %s", what, problem, within)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func wantAppState(t *testing.T, c *harness.Client, appID, state, health string) appStatus {
	t.Helper()
	var last appStatus
	eventually(t, time.Minute, appID+" "+state+" and "+health, func() string {
		last = appStatusOf(t, c, appID)
		if last.State != state || last.Health != health {
			return last.State + " and " + last.Health
		}
		return ""
	})
	return last
}

func appAnswers(t *testing.T, hub *harness.Hub, url string) bool {
	t.Helper()
	probe := &http.Client{Transport: hub.Transport(), Timeout: 10 * time.Second}
	resp, err := probe.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 300
}

func installNotes(t *testing.T, admin *harness.Client, id string) {
	t.Helper()
	if r := install(admin, id); r.StatusCode != http.StatusCreated {
		t.Fatalf("install %s: %s %s", id, r.Status, r.Body)
	}
}

func TestAdminStopsStartsAndRestartsAnApp(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	app := hub.Client(t)
	if r := app.DoURL(http.MethodPost, notesURL+"/notes", map[string]string{"text": "milk"}); r.StatusCode != http.StatusCreated {
		t.Fatalf("adding a note: %s %s", r.Status, r.Body)
	}

	st := wantAppState(t, admin, notesID, "running", "healthy")
	if st.Name != "Fixture Notes" || st.URL != notesURL {
		t.Fatalf("status = %+v", st)
	}

	if r := admin.Post("/api/v1/apps/"+notesID+"/stop", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("stop: %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "stopped", "unknown")
	if appAnswers(t, hub, notesURL+"/healthz") {
		t.Fatal("a stopped App still answers")
	}
	// It stays installed, and the Hub keeps it stopped across its own
	// restart.
	if apps := installedApps(t, admin); len(apps) != 1 {
		t.Fatalf("installed Apps after stop = %+v", apps)
	}
	hub.Restart(t, "hub")
	admin = signedInAgain(t, hub, admin)
	wantAppState(t, admin, notesID, "stopped", "unknown")

	if r := admin.Post("/api/v1/apps/"+notesID+"/start", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("start: %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	var notes struct{ Notes []string }
	app.DoURL(http.MethodGet, notesURL+"/notes", nil).JSON(t, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0] != "milk" {
		t.Fatalf("notes after a stop and start = %v", notes.Notes)
	}

	// A restart starts the App afresh: its process forgets it was told
	// to fail its health check.
	if r := app.DoURL(http.MethodPost, notesURL+"/sick", nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("making the App sick: %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "running", "unhealthy")
	if r := admin.Post("/api/v1/apps/"+notesID+"/restart", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("restart: %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	// Restarting a stopped App starts it.
	admin.Post("/api/v1/apps/"+notesID+"/stop", nil)
	if r := admin.Post("/api/v1/apps/"+notesID+"/restart", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("restart of a stopped App: %s %s", r.Status, r.Body)
	}
	wantAppState(t, admin, notesID, "running", "healthy")

	for _, action := range []string{"stop", "start", "restart"} {
		wantError(t, action+" of an App that is not installed",
			admin.Post("/api/v1/apps/org.example.missing/"+action, nil), http.StatusNotFound, "not_installed")
	}
	wantError(t, "status of an App that is not installed",
		admin.Get("/api/v1/apps/org.example.missing"), http.StatusNotFound, "not_installed")
}

// signedInAgain returns a client for the same session, after a Hub
// restart (sessions live in the Hub's database, so they survive it).
func signedInAgain(t *testing.T, hub *harness.Hub, c *harness.Client) *harness.Client {
	t.Helper()
	again := hub.Client(t)
	again.SetCookies(c.Cookies())
	return again
}

func TestAdminReadsAnAppsLogsAndDiskUse(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)

	before := appStatusOf(t, admin, notesID).DataBytes
	if before <= 0 {
		t.Fatalf("App Data size = %d, want the size of its database", before)
	}
	app := hub.Client(t)
	long := strings.Repeat("x", 1<<20)
	for i := 0; i < 8; i++ {
		if r := app.DoURL(http.MethodPost, notesURL+"/notes", map[string]string{"text": long}); r.StatusCode != http.StatusCreated {
			t.Fatalf("adding a note: %s %s", r.Status, r.Body)
		}
	}
	if r := app.DoURL(http.MethodPost, notesURL+"/notes", map[string]string{"text": "milk"}); r.StatusCode != http.StatusCreated {
		t.Fatalf("adding a note: %s %s", r.Status, r.Body)
	}
	if after := appStatusOf(t, admin, notesID).DataBytes; after <= before {
		t.Fatalf("App Data size went from %d to %d after storing notes", before, after)
	}

	var lines []logLine
	eventually(t, 30*time.Second, "the note in the App's logs", func() string {
		r := admin.Get("/api/v1/apps/" + notesID + "/logs")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("logs: %s %s", r.Status, r.Body)
		}
		var out struct{ Lines []logLine }
		r.JSON(t, &out)
		lines = out.Lines
		for _, l := range lines {
			if strings.Contains(l.Text, `added note "milk"`) {
				return ""
			}
		}
		return "missing"
	})
	if !strings.Contains(lines[0].Text, "notes started") || lines[0].Container != "web" || lines[0].Stream != "stderr" {
		t.Fatalf("first log line = %+v, want the App's start, from its web container", lines[0])
	}
	for i := 1; i < len(lines); i++ {
		if lines[i].Time.Before(lines[i-1].Time) {
			t.Fatalf("log lines out of order: %+v then %+v", lines[i-1], lines[i])
		}
	}

	r := admin.Get("/api/v1/apps/" + notesID + "/logs?tail=1")
	var last struct{ Lines []logLine }
	r.JSON(t, &last)
	if len(last.Lines) != 1 || !strings.Contains(last.Lines[0].Text, "milk") {
		t.Fatalf("the last log line = %+v", last.Lines)
	}
	wantError(t, "logs with a bad tail", admin.Get("/api/v1/apps/"+notesID+"/logs?tail=lots"), http.StatusBadRequest, "bad_request")
	wantError(t, "logs of an App that is not installed", admin.Get("/api/v1/apps/org.example.missing/logs"), http.StatusNotFound, "not_installed")
}

func TestAnUnhealthyAppRaisesAnAlertUntilItRecovers(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source), fastChecks)
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	app := hub.Client(t)

	if _, ok := findAlert(alerts(t, admin), "app_unhealthy", notesID); ok {
		t.Fatal("a healthy App has an Alert")
	}
	app.DoURL(http.MethodPost, notesURL+"/sick", nil)
	var got alert
	eventually(t, time.Minute, "an Alert for the unhealthy App", func() string {
		var ok bool
		if got, ok = findAlert(alerts(t, admin), "app_unhealthy", notesID); !ok {
			return "none"
		}
		return ""
	})
	if !strings.Contains(got.Message, "Fixture Notes") || got.RaisedAt.IsZero() {
		t.Fatalf("Alert = %+v, want it to name the App", got)
	}

	app.DoURL(http.MethodPost, notesURL+"/well", nil)
	eventually(t, time.Minute, "the Alert cleared once the App is healthy", func() string {
		if _, ok := findAlert(alerts(t, admin), "app_unhealthy", notesID); ok {
			return "raised"
		}
		return ""
	})

	// An App an Admin stopped on purpose is not a problem.
	admin.Post("/api/v1/apps/"+notesID+"/stop", nil)
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if _, ok := findAlert(alerts(t, admin), "app_unhealthy", notesID); ok {
			t.Fatal("a stopped App raised an Alert")
		}
	}
}

func TestACrashingAppLeavesTheHubAndOtherAppsRunning(t *testing.T) {
	t.Parallel()
	const otherID = "org.ollinone.fixture.other"
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: func(m string) string {
			m = strings.Replace(m, "id: "+notesID, "id: "+otherID, 1)
			return strings.Replace(m, "address: notes", "address: other", 1)
		}})
	hub := harness.Start(t, harness.WithOfficialSource(source), fastChecks)
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	installNotes(t, admin, otherID)
	otherURL := "https://other." + harness.DefaultHost

	for i := 1; i <= 3; i++ {
		hub.Client(t).DoURL(http.MethodPost, notesURL+"/crash", nil)
		if r := admin.Get("/api/v1/health"); r.StatusCode != http.StatusOK {
			t.Fatalf("the Hub after an App crashed: %s %s", r.Status, r.Body)
		}
		if !appAnswers(t, hub, otherURL+"/healthz") {
			t.Fatal("another App stopped answering when one crashed")
		}
		// Docker restarts it, and the Admin sees it crashed.
		eventually(t, time.Minute, "the crashed App back up", func() string {
			st := appStatusOf(t, admin, notesID)
			if st.Restarts < i || st.State != "running" || st.Health != "healthy" {
				return fmt.Sprintf("%s and %s after %d restarts", st.State, st.Health, st.Restarts)
			}
			return ""
		})
	}
	if st := appStatusOf(t, admin, otherID); st.State != "running" || st.Health != "healthy" || st.Restarts != 0 {
		t.Fatalf("the other App = %+v", st)
	}
}

func TestANearlyFullDiskRaisesAnAlert(t *testing.T) {
	t.Parallel()
	// Any disk is more than 1% full.
	hub := harness.Start(t, fastChecks, harness.WithEnv("OLLINONE_DISK_ALERT_PERCENT", "1"))
	admin := signedInAdmin(t, hub)
	eventually(t, time.Minute, "an Alert for the disk", func() string {
		for _, a := range alerts(t, admin) {
			if a.Kind == "disk_nearly_full" {
				if !strings.Contains(a.Message, "% full") {
					t.Fatalf("Alert = %+v, want how full the disk is", a)
				}
				return ""
			}
		}
		return "none"
	})
}
