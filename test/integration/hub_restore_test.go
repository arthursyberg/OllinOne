//go:build integration

package integration

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type hubSetupStatus struct {
	Open       bool
	CanRestore bool
	Restore    *struct {
		State    string
		Error    string
		Problems []string
	}
}

func setupStatusOf(t *testing.T, c *harness.Client) hubSetupStatus {
	t.Helper()
	r := c.Get("/api/v1/setup")
	wantStatus(t, "setup status", r, http.StatusOK)
	var st hubSetupStatus
	r.JSON(t, &st)
	return st
}

// waitRestored waits through the Hub's restart until its restore ended.
func waitRestored(t *testing.T, hub *harness.Hub) hubSetupStatus {
	t.Helper()
	deadline := time.Now().Add(8 * time.Minute)
	var last string
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		if err := hub.TryReady(); err != nil {
			last = err.Error()
			continue
		}
		st := setupStatusOf(t, hub.Client(t))
		if st.Restore != nil && st.Restore.State != "restoring" {
			return st
		}
		last = "still restoring"
	}
	t.Fatalf("the Hub was not restored in time: %s", last)
	return hubSetupStatus{}
}

func TestAWholeHubIsRestoredOntoAFreshCore(t *testing.T) {
	t.Parallel()
	folders := t.TempDir()
	drive := filepath.Join(folders, "drive")
	if err := os.Mkdir(drive, 0o777); err != nil {
		t.Fatal(err)
	}
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithoutSisterApp})
	opts := []harness.Option{harness.WithOfficialSource(source),
		harness.WithEnv("OLLINONE_BACKUP_HOST_FOLDERS", folders),
		harness.WithEnv("OLLINONE_USER_DELETION_GRACE", "2s"),
		harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s"),
		harness.WithEnv("OLLINONE_NOTICE_RETRY_MIN", "1s")}

	// The Hub that dies: two Apps, one of them Uninstalled with its App
	// Data kept, a User, and a deleted User the App has not erased yet.
	old := harness.Start(t, opts...)
	t.Cleanup(func() { onHost(t, old.Project(), folders, "rm -rf /dest/*") })
	ana := setUpAdminWithSecondFactor(t, old, "ana")
	admin := ana.client
	installNotes(t, admin, notesID)
	installNotes(t, admin, otherID)
	writeNotesData(t, admin, notesURL)
	writeNotesData(t, admin, otherURL)
	otherBefore := readNotesData(t, admin, otherURL)
	wantStatus(t, "uninstalling the other App", uninstall(admin, otherID, nil), http.StatusNoContent)
	anaInApp := continueToApp(t, admin, openApp(t, admin))
	bo := invite(t, old, admin, "bo", "bo's long password")
	boID := continueToApp(t, bo, openApp(t, bo)).Subject
	addNote(t, admin, notesURL, "bo's diary", boID, false)
	wantStatus(t, "the App refusing notices", admin.DoURL(http.MethodPost, notesURL+"/notices/refuse", nil), http.StatusNoContent)
	deleteUser(t, admin, "bo")
	eventually(t, time.Minute, "bo erased by the Hub", func() string {
		if deletionOf(t, admin, boID).ErasedAt == nil {
			return "not yet"
		}
		return ""
	})
	notesBefore := readNotesData(t, admin, notesURL)
	if !slices.Contains(notesBefore.notes, "bo's diary") {
		t.Fatalf("the App erased bo while refusing notices: %+v", notesBefore)
	}
	wantStatus(t, "adding the drive", setDestination(admin, "external", map[string]string{"kind": "folder", "path": drive}), http.StatusNoContent)
	backup := takeBackup(t, admin)

	// A fresh Core: first-run setup offers to restore instead.
	fresh := harness.Start(t, opts...)
	c := fresh.SetupClient(t)
	if st := setupStatusOf(t, c); !st.Open || !st.CanRestore || st.Restore != nil {
		t.Fatalf("a fresh Hub's setup = %+v, want it open and offering to restore", st)
	}
	restore := func(key string, where map[string]string) *harness.Response {
		body := map[string]string{"backupKey": key}
		for k, v := range where {
			body[k] = v
		}
		return c.WithTimeout(3*time.Minute).Post("/api/v1/setup/restore", body)
	}
	folder := map[string]string{"kind": "folder", "path": drive}
	wrongKey := strings.Repeat("ABCDE-", 7) + "ABCDE"
	wantError(t, "restoring with a wrong key", restore(wrongKey, folder), http.StatusUnprocessableEntity, "wrong_backup_key")
	wantError(t, "restoring from a folder with no backups", restore(ana.backupKey, map[string]string{"kind": "folder", "path": folders}),
		http.StatusNotFound, "no_backup")
	wantError(t, "restoring from outside the allowed folders", restore(ana.backupKey, map[string]string{"kind": "folder", "path": "/etc"}),
		http.StatusUnprocessableEntity, "invalid_destination")

	// The key as typed from paper: any case, spaces for dashes.
	r := restore(strings.ToLower(strings.ReplaceAll(ana.backupKey, "-", " ")), folder)
	wantStatus(t, "restoring the Hub", r, http.StatusAccepted)
	var started struct{ Backup backupInfo }
	r.JSON(t, &started)
	// Each destination holds its own copy of a backup, under its own id.
	if d := started.Backup.TakenAt.Sub(backup.TakenAt); d < -time.Minute || d > time.Minute || !slices.Equal(started.Backup.Apps, backup.Apps) {
		t.Fatalf("restoring backup %+v, want the latest, %+v", started.Backup, backup)
	}
	st := waitRestored(t, fresh)
	if st.Open || st.Restore.State != "restored" || len(st.Restore.Problems) != 0 {
		t.Fatalf("after the restore, setup = %+v %+v", st, st.Restore)
	}

	// Home devices keep trusting the Hub: its certificate authority is
	// the old one.
	if !fresh.RootCA().Equal(old.RootCA()) || !downloadRoot(t, fresh).Equal(old.RootCA()) {
		t.Fatal("the restored Hub serves another root certificate")
	}

	// The Admin signs in as before, and finds the Apps as they were.
	admin = fresh.Client(t)
	r = signIn(admin, map[string]string{"username": "ana", "password": ana.password, "code": ana.auth.code()})
	wantStatus(t, "signing in to the restored Hub", r, http.StatusOK)
	if apps := installedApps(t, admin); len(apps) != 1 || apps[0].ID != notesID {
		t.Fatalf("installed Apps after the restore = %+v", apps)
	}
	wantAppState(t, admin, notesID, "running", "healthy")
	if got := continueToApp(t, admin, openApp(t, admin)); got.Subject != anaInApp.Subject {
		t.Fatalf("ana arrives at the App as %+v, want %+v", got, anaInApp)
	}
	notesAfter := readNotesData(t, admin, notesURL)
	if notesAfter.redis != notesBefore.redis || notesAfter.file != notesBefore.file || notesAfter.key != notesBefore.key ||
		!slices.Contains(notesAfter.notes, "milk") {
		t.Fatalf("after the restore the App finds %+v, want %+v", notesAfter, notesBefore)
	}

	// The deleted-User list was replayed: bo stays gone.
	if slices.Contains(notesAfter.notes, "bo's diary") {
		t.Fatalf("the restore brought bo's diary back: %+v", notesAfter.notes)
	}
	wantError(t, "bo signing in", signIn(fresh.Client(t), map[string]string{"username": "bo", "password": "bo's long password"}),
		http.StatusUnauthorized, "bad_credentials")

	// Kept App Data came back too, and backups carry on where they went.
	installNotes(t, admin, otherID)
	if got := readNotesData(t, admin, otherURL); !sameData(got, otherBefore) {
		t.Fatalf("the reinstalled App finds %+v, want its kept %+v", got, otherBefore)
	}
	if list, _ := destinationsOf(t, admin); len(list) != 2 || list[1].Name != "external" {
		t.Fatalf("destinations after the restore = %+v", list)
	}
	takeBackup(t, admin)
	if r := fresh.SetupClient(t).Post("/api/v1/setup/restore", map[string]string{"backupKey": ana.backupKey, "kind": "folder", "path": drive}); r.StatusCode != http.StatusForbidden && r.StatusCode != http.StatusConflict {
		t.Fatalf("restoring a Hub that is set up: %s %s", r.Status, r.Body)
	}
}
