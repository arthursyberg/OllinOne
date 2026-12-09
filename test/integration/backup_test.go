//go:build integration

package integration

import (
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type backupInfo struct {
	ID      string
	TakenAt time.Time
	Kind    string
	Apps    []string
}

func takeBackup(t *testing.T, admin *harness.Client) backupInfo {
	t.Helper()
	r := admin.WithTimeout(5*time.Minute).Post("/api/v1/backups", nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("backing up: %s %s", r.Status, r.Body)
	}
	var out struct{ Backup backupInfo }
	r.JSON(t, &out)
	return out.Backup
}

func backupsOf(t *testing.T, admin *harness.Client) []backupInfo {
	t.Helper()
	r := admin.WithTimeout(time.Minute).Get("/api/v1/backups")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("listing backups: %s %s", r.Status, r.Body)
	}
	var out struct{ Backups []backupInfo }
	r.JSON(t, &out)
	return out.Backups
}

func restoreApp(admin *harness.Client, backupID, appID string) *harness.Response {
	return admin.WithTimeout(5*time.Minute).Post("/api/v1/backups/"+backupID+"/restore", map[string]string{"app": appID})
}

func changeNotesData(t *testing.T, c *harness.Client, url string) {
	t.Helper()
	for _, r := range []*harness.Response{
		c.DoURL(http.MethodPost, url+"/notes", map[string]string{"text": "eggs"}),
		c.DoURL(http.MethodPut, url+"/redis?key=k&value=changed", nil),
		c.DoURL(http.MethodPut, url+"/files?name=a.txt", "changed file"),
	} {
		if r.StatusCode >= 300 {
			t.Fatalf("changing App Data: %s %s", r.Status, r.Body)
		}
	}
}

func sameData(a, b notesApp) bool {
	return slices.Equal(a.notes, b.notes) && a.redis == b.redis && a.file == b.file && a.key == b.key
}

func TestAdminRestoresOneAppToABackup(t *testing.T) {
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
	url, otherURL := notesURL, "https://other."+harness.Domain
	writeNotesData(t, c, url)
	writeNotesData(t, c, otherURL)
	before := readNotesData(t, c, url)

	if list := backupsOf(t, admin); len(list) != 0 {
		t.Fatalf("a new Hub lists backups: %+v", list)
	}
	b := takeBackup(t, admin)
	if b.ID == "" || b.Kind != "on-demand" || !slices.Contains(b.Apps, notesID) || !slices.Contains(b.Apps, otherID) {
		t.Fatalf("on-demand backup = %+v", b)
	}
	if list := backupsOf(t, admin); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("backups = %+v, want the one just taken", list)
	}

	// Both Apps change; only one is restored.
	changeNotesData(t, c, url)
	changeNotesData(t, c, otherURL)
	otherChanged := readNotesData(t, c, otherURL)
	if r := restoreApp(admin, b.ID, notesID); r.StatusCode != http.StatusNoContent {
		t.Fatalf("restoring the notes App: %s %s", r.Status, r.Body)
	}
	if after := readNotesData(t, c, url); !sameData(after, before) {
		t.Fatalf("after the restore the App finds %+v, want %+v", after, before)
	}
	if got := readNotesData(t, c, otherURL); !sameData(got, otherChanged) {
		t.Fatalf("restoring one App changed another: %+v, want %+v", got, otherChanged)
	}
	wantAppState(t, admin, notesID, "running", "healthy")

	// A short id works as well; unknown backups and Apps are refused.
	if r := restoreApp(admin, b.ID[:8], notesID); r.StatusCode != http.StatusNoContent {
		t.Fatalf("restoring by short id: %s %s", r.Status, r.Body)
	}
	if r := restoreApp(admin, "deadbeef", notesID); r.StatusCode != http.StatusNotFound {
		t.Fatalf("restoring from an unknown backup: %s %s", r.Status, r.Body)
	}
	if r := restoreApp(admin, b.ID, "org.example.missing"); r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("restoring an App the backup lacks: %s %s", r.Status, r.Body)
	}
	for _, a := range alerts(t, admin) {
		if strings.HasPrefix(a.Kind, "backup_") {
			t.Fatalf("backup Alert after good backups: %+v", a)
		}
	}
}

func TestBackupsKeepUninstalledAppsDataAndItsSecrets(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	c := hub.Client(t)
	writeNotesData(t, c, notesURL)
	before := readNotesData(t, c, notesURL)

	// The kept App Data of an Uninstalled App is backed up too.
	if r := uninstall(admin, notesID, nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Uninstall: %s %s", r.Status, r.Body)
	}
	b := takeBackup(t, admin)
	if !slices.Contains(b.Apps, notesID) {
		t.Fatalf("the backup leaves out the Uninstalled App's data: %+v", b)
	}

	// Purged and installed afresh, the App has new secrets and no data...
	if r := purgeKept(admin, notesID, "Fixture Notes"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("Purge: %s %s", r.Status, r.Body)
	}
	if r := restoreApp(admin, b.ID, notesID); r.StatusCode != http.StatusConflict {
		t.Fatalf("restoring a Purged App that is not installed: %s %s", r.Status, r.Body)
	}
	installNotes(t, admin, notesID)
	if fresh := readNotesData(t, c, notesURL); fresh.key == before.key || len(fresh.notes) != 0 {
		t.Fatalf("a fresh install finds %+v", fresh)
	}
	// ...and the restore brings back its data with the secrets that go
	// with it: the App opens its restored database with them.
	if r := restoreApp(admin, b.ID, notesID); r.StatusCode != http.StatusNoContent {
		t.Fatalf("restore: %s %s", r.Status, r.Body)
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("after the restore the App finds %+v, want %+v", after, before)
	}
}

func TestBackupProblemsAreAlerts(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t, fastChecks, harness.WithEnv("OLLINONE_BACKUP_MAX_AGE", "3s"))
	admin := signedInAdmin(t, hub)

	// No backup for longer than allowed is an Alert, until one succeeds.
	eventually(t, time.Minute, "the overdue backup Alert", func() string {
		if _, ok := findAlert(alerts(t, admin), "backup_overdue", "hub-disk"); !ok {
			return "missing"
		}
		return ""
	})
	first := takeBackup(t, admin)
	if _, ok := findAlert(alerts(t, admin), "backup_overdue", "hub-disk"); ok {
		t.Fatal("the overdue Alert stays after a backup succeeded")
	}

	// Retention keeps the last backup of each day (and, while the history
	// is shorter than the policy, the oldest one): a third backup today
	// prunes the second.
	second := takeBackup(t, admin)
	third := takeBackup(t, admin)
	list := backupsOf(t, admin)
	if len(list) != 2 || list[0].ID != third.ID || list[1].ID != first.ID || second.ID == first.ID {
		t.Fatalf("backups after three today = %+v, want %s and %s", list, third.ID, first.ID)
	}

	// A damaged repository makes backups fail, which is an Alert.
	out, err := exec.Command("docker", "run", "--rm", "--label", "ollinone.instance="+hub.Project(), "--entrypoint", "sh", "--volume", hub.Project()+"-backups:/repo",
		"restic/restic:0.20.0", "-c", "echo damaged > /repo/config").CombinedOutput()
	if err != nil {
		t.Fatalf("damaging the repository: %v %s", err, out)
	}
	if r := admin.WithTimeout(5*time.Minute).Post("/api/v1/backups", nil); r.StatusCode != http.StatusBadGateway {
		t.Fatalf("backing up to a damaged repository: %s %s", r.Status, r.Body)
	}
	if a, ok := findAlert(alerts(t, admin), "backup_failed", "hub-disk"); !ok || a.Message == "" {
		t.Fatalf("no backup_failed Alert: %+v", alerts(t, admin))
	}
}

func TestRecoveryKitHoldsTheBackupKey(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	c := hub.SetupClient(t)
	r := c.Post("/api/v1/setup", map[string]string{"username": "ana", "password": "a long admin password"})
	var started setupStarted
	r.JSON(t, &started)
	if len(started.RecoveryKit.BackupKey) < 40 {
		t.Fatalf("setup's Recovery Kit has no backup key: %s", r.Body)
	}
	if r := c.Post("/api/v1/setup/complete", map[string]string{
		"setupToken": started.SetupToken, "recoveryCode": started.RecoveryKit.RecoveryCode}); r.StatusCode != http.StatusOK {
		t.Fatalf("finish setup: %s %s", r.Status, r.Body)
	}
	turnOnSecondFactor(t, c)
	kit := func() (saved bool, key string) {
		var out struct {
			BackupKeySaved bool
			BackupKey      string
		}
		r := c.Get("/api/v1/recovery-kit")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("recovery kit: %s %s", r.Status, r.Body)
		}
		r.JSON(t, &out)
		return out.BackupKeySaved, out.BackupKey
	}
	// Setup's Kit was confirmed, so the key is saved and not shown again.
	if saved, key := kit(); !saved || key != "" {
		t.Fatalf("after setup: saved %v, key %q", saved, key)
	}

	// A Hub whose backup key changed (as one set up before backups
	// existed gets one) asks the Admin to save the updated Kit.
	hub.Compose(t, "exec", "-T", "hub", "rm", "/var/lib/ollinone/hub/backup.key")
	hub.Restart(t, "hub")
	saved, key := kit()
	if saved || len(key) < 40 || key == started.RecoveryKit.BackupKey {
		t.Fatalf("after the key changed: saved %v, key %q", saved, key)
	}
	if r := c.Post("/api/v1/recovery-kit/saved", map[string]string{"backupKey": "not it"}); r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("confirming a wrong key: %s %s", r.Status, r.Body)
	}
	if r := c.Post("/api/v1/recovery-kit/saved", map[string]string{"backupKey": strings.ToLower(key)}); r.StatusCode != http.StatusOK {
		t.Fatalf("confirming the key: %s %s", r.Status, r.Body)
	}
	if saved, key := kit(); !saved || key != "" {
		t.Fatalf("after confirming: saved %v, key %q", saved, key)
	}
}
