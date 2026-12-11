//go:build integration

package integration

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

const otherURL = "https://other." + harness.Domain

type userDeletion struct {
	ID        string
	Username  *string
	DeletedBy string
	EraseAt   time.Time
	ErasedAt  *time.Time
	CanUndo   bool
	Complete  bool
	Apps      []struct {
		ID          string
		Name        string
		Installed   bool
		Attempts    int
		LastError   string
		ConfirmedAt *time.Time
	}
}

func userDeletions(t *testing.T, admin *harness.Client) []userDeletion {
	t.Helper()
	r := admin.Get("/api/v1/user-deletions")
	wantStatus(t, "listing User Deletions", r, http.StatusOK)
	var out struct{ Deletions []userDeletion }
	r.JSON(t, &out)
	return out.Deletions
}

func deletionOf(t *testing.T, admin *harness.Client, id string) userDeletion {
	t.Helper()
	for _, d := range userDeletions(t, admin) {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no User Deletion %s", id)
	return userDeletion{}
}

func deleteUser(t *testing.T, admin *harness.Client, username string) userDeletion {
	t.Helper()
	r := admin.Do(http.MethodDelete, "/api/v1/users/"+username, nil)
	wantStatus(t, "deleting "+username, r, http.StatusAccepted)
	var d userDeletion
	r.JSON(t, &d)
	return d
}

type ownedNote struct {
	Text   string
	Owner  string
	Shared bool
}

func addNote(t *testing.T, c *harness.Client, appURL, text, owner string, shared bool) {
	t.Helper()
	r := c.DoURL(http.MethodPost, appURL+"/notes", map[string]any{"text": text, "owner": owner, "shared": shared})
	wantStatus(t, "adding a note", r, http.StatusCreated)
}

func ownedNotes(t *testing.T, c *harness.Client, appURL string) []ownedNote {
	t.Helper()
	r := c.DoURL(http.MethodGet, appURL+"/notes/owners", nil)
	wantStatus(t, "listing notes", r, http.StatusOK)
	var out struct{ Notes []ownedNote }
	r.JSON(t, &out)
	return out.Notes
}

// noticesReceived lists the subjects of the User Deletion notices the
// fixture App acted on.
func noticesReceived(t *testing.T, c *harness.Client, appURL string) []string {
	t.Helper()
	r := c.DoURL(http.MethodGet, appURL+"/ollinone/notices", nil)
	wantStatus(t, "listing notices the App received", r, http.StatusOK)
	var out struct{ Notices []struct{ Subject string } }
	r.JSON(t, &out)
	var subjects []string
	for _, n := range out.Notices {
		subjects = append(subjects, n.Subject)
	}
	return subjects
}

func TestDeletingAUserSignsThemOutEverywhereUntilUndone(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	boInApp := hub.Client(t)
	boInApp.SetCookies(bo.Cookies())
	who := continueToApp(t, boInApp, openApp(t, boInApp))
	phone := pair(t, hub, bo, notesID, "Bo's phone")
	wantStatus(t, "the phone refreshing", phone.refresh(), http.StatusOK)
	addNote(t, admin, notesURL, "bo's note", who.Subject, false)

	// An Admin cannot delete themselves, nor the last Admin.
	wantError(t, "the Admin deleting themselves", admin.Do(http.MethodDelete, "/api/v1/users/ana", nil),
		http.StatusConflict, "delete_self")
	wantError(t, "a User deleting someone", bo.Do(http.MethodDelete, "/api/v1/users/ana", nil),
		http.StatusForbidden, "admin_only")
	wantError(t, "deleting nobody", admin.Do(http.MethodDelete, "/api/v1/users/nobody", nil),
		http.StatusNotFound, "not_found")

	d := deleteUser(t, admin, "bo")
	if d.ID != who.Subject || d.Username == nil || *d.Username != "bo" || !d.CanUndo || d.DeletedBy != "ana" {
		t.Fatalf("the deletion is %+v, want bo's (%s), undoable, by ana", d, who.Subject)
	}
	if left := time.Until(d.EraseAt); left < 23*time.Hour || left > 25*time.Hour {
		t.Fatalf("bo is to be erased at %s, want in 24 hours", d.EraseAt)
	}

	// Signed out everywhere at once: the Hub, the App, the phone.
	wantStatus(t, "bo's Hub session", bo.Get("/api/v1/session"), http.StatusUnauthorized)
	wantError(t, "bo signing in again", signIn(hub.Client(t), map[string]string{"username": "bo", "password": "bo's long password"}),
		http.StatusUnauthorized, "bad_credentials")
	if r := phone.callApp(notesURL); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the App still accepts bo's phone: %s %s", r.Status, r.Body)
	}
	if r := phone.refresh(); r.StatusCode == http.StatusOK {
		t.Fatal("bo's phone still gets tokens")
	}
	var me appUser
	boInApp.DoURL(http.MethodGet, notesURL+"/me", nil).JSON(t, &me)
	if me.UserinfoError == "" {
		t.Fatalf("the Hub still vouches for bo to the App: %+v", me)
	}
	r := admin.Get("/api/v1/users")
	var users struct{ Users []struct{ Username string } }
	r.JSON(t, &users)
	if len(users.Users) != 1 || users.Users[0].Username != "ana" {
		t.Fatalf("the Users are %+v, want only ana", users.Users)
	}
	wantError(t, "deleting bo twice", admin.Do(http.MethodDelete, "/api/v1/users/bo", nil), http.StatusNotFound, "not_found")

	// Undone within the window, bo is back as before; no App was told.
	r = admin.Post("/api/v1/user-deletions/"+d.ID+"/undo", nil)
	wantStatus(t, "undoing", r, http.StatusOK)
	bo = signedInClient(t, hub, "bo", "bo's long password")
	if again := continueToApp(t, bo, openApp(t, bo)); again.Subject != who.Subject {
		t.Fatalf("bo is back as %+v, want subject %s", again, who.Subject)
	}
	if list := userDeletions(t, admin); len(list) != 0 {
		t.Fatalf("after undoing, the User Deletions are %+v", list)
	}
	wantError(t, "undoing twice", admin.Post("/api/v1/user-deletions/"+d.ID+"/undo", nil), http.StatusNotFound, "not_found")
	if notes := ownedNotes(t, admin, notesURL); len(notes) != 1 {
		t.Fatalf("after undoing, the App's notes are %+v", notes)
	}
	if got := noticesReceived(t, admin, notesURL); len(got) != 0 {
		t.Fatalf("the App was sent notices %v for an undone deletion", got)
	}

	// A deleted Admin no longer counts towards the Hub keeping one.
	wantStatus(t, "promoting bo", admin.Do(http.MethodPut, "/api/v1/users/bo/role", map[string]string{"role": "admin"}), http.StatusOK)
	deleteUser(t, admin, "bo")
	wantError(t, "demoting the last Admin left", admin.Do(http.MethodPut, "/api/v1/users/ana/role", map[string]string{"role": "user"}),
		http.StatusConflict, "last_admin")
}

// However a User Deletion and the last step of their phones' sign-ins
// interleave, no phone of the deleted User's is left signed in. Every order
// the rounds happen to hit must end the same way.
func TestAPhoneSigningInWhileItsUserIsDeletedEndsUpSignedOut(t *testing.T) {
	t.Parallel()
	hub, admin := pairingHub(t)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	qr := qrCodes(t, bo)[notesID].URI
	// No more phones: trading a code takes two of the Hub's few database
	// connections.
	phones := make([]*sisterApp, 2)
	for i := range phones {
		phones[i] = scan(t, hub, qr, "Bo's phone")
	}
	for round := range 20 {
		codes := make([]string, len(phones))
		for i, p := range phones {
			p.access, p.refreshToken, p.nonce = "", "", random()
			codes[i] = p.code(agree(t, bo, p.open(bo)))
		}
		var all sync.WaitGroup
		for i, p := range phones {
			all.Add(1)
			go func() {
				defer all.Done()
				p.redeem(codes[i], p.verifier)
			}()
		}
		// Some rounds give the phones a small head start.
		time.Sleep(time.Duration(round%4) * 500 * time.Microsecond)
		d := deleteUser(t, admin, "bo")
		all.Wait()

		// Undoing shows what the deletion left: it signs nothing in again.
		wantStatus(t, "undoing", admin.Post("/api/v1/user-deletions/"+d.ID+"/undo", nil), http.StatusOK)
		if list := devices(t, admin, "/api/v1/users/bo/devices"); len(list) != 0 {
			t.Fatalf("round %d left bo's phones %+v", round, list)
		}
		signedIn := 0
		for _, p := range phones {
			if p.access == "" {
				continue
			}
			signedIn++
			if r := p.callApp(notesURL); r.StatusCode != http.StatusUnauthorized {
				t.Fatalf("round %d: the App accepts a phone: %s %s", round, r.Status, r.Body)
			}
			if r := p.refresh(); r.StatusCode != http.StatusBadRequest {
				t.Fatalf("round %d: a phone refreshing: %s %s", round, r.Status, r.Body)
			}
		}
		t.Logf("round %d: %d of %d phones got tokens before the deletion", round, signedIn, len(phones))
		wantStatus(t, "bo signing in again", signIn(bo, map[string]string{"username": "bo", "password": "bo's long password"}), http.StatusOK)
	}
}

func TestAfterTheUndoWindowEveryAppErasesTheDeletedUser(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: otherWithoutSisterApp})
	hub := harness.Start(t, harness.WithOfficialSource(source),
		harness.WithEnv("OLLINONE_USER_DELETION_GRACE", "5s"),
		harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s"),
		harness.WithEnv("OLLINONE_NOTICE_RETRY_MIN", "1s"))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	installNotes(t, admin, otherID)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	cy := invite(t, hub, admin, "cy", "cy's long password")
	boID := continueToApp(t, bo, openApp(t, bo)).Subject
	cyID := continueToApp(t, cy, openApp(t, cy)).Subject
	for _, url := range []string{notesURL, otherURL} {
		addNote(t, admin, url, "bo's diary", boID, false)
		addNote(t, admin, url, "shopping list bo shared", boID, true)
		addNote(t, admin, url, "cy's diary", cyID, false)
	}
	// One App is Uninstalled, keeping its App Data; the other is down
	// for notices.
	wantStatus(t, "uninstalling the other App", uninstall(admin, otherID, nil), http.StatusNoContent)
	wantStatus(t, "the App refusing notices", admin.DoURL(http.MethodPost, notesURL+"/notices/refuse", nil), http.StatusNoContent)

	d := deleteUser(t, admin, "bo")
	eventually(t, time.Minute, "bo erased and the App sent a notice", func() string {
		d = deletionOf(t, admin, boID)
		if d.ErasedAt == nil || d.Username != nil || d.CanUndo {
			return "bo is not erased yet"
		}
		for _, a := range d.Apps {
			if a.ID == notesID && a.Attempts >= 2 && a.ConfirmedAt == nil && a.LastError != "" {
				return ""
			}
		}
		return "the App has not been retried"
	})
	wantError(t, "undoing too late", admin.Post("/api/v1/user-deletions/"+boID+"/undo", nil), http.StatusConflict, "too_late")
	if d.Complete || len(d.Apps) != 2 {
		t.Fatalf("the deletion is %+v, want two Apps, unconfirmed", d)
	}
	for _, a := range d.Apps {
		if a.ID == otherID && (a.Installed || a.ConfirmedAt != nil || a.Attempts != 0) {
			t.Fatalf("the Uninstalled App's notice is %+v, want it waiting", a)
		}
	}

	// Nobody but the Hub can tell an App to erase someone.
	r := admin.DoURL(http.MethodPost, notesURL+"/ollinone/notices",
		map[string]any{"id": "user.deleted/" + cyID, "type": "user.deleted", "app": notesID, "subject": cyID})
	wantStatus(t, "an unsigned notice", r, http.StatusUnauthorized)

	// Once the App takes notices again, the retry gets through.
	wantStatus(t, "the App accepting notices", admin.DoURL(http.MethodPost, notesURL+"/notices/accept", nil), http.StatusNoContent)
	eventually(t, time.Minute, "the App confirming", func() string {
		for _, a := range deletionOf(t, admin, boID).Apps {
			if a.ID == notesID && a.ConfirmedAt != nil {
				return ""
			}
		}
		return "not confirmed"
	})
	want := []ownedNote{{"shopping list bo shared", "deleted user", true}, {"cy's diary", cyID, false}}
	if got := ownedNotes(t, admin, notesURL); !slices.Equal(got, want) {
		t.Fatalf("after bo's deletion the App holds %+v, want %+v", got, want)
	}
	if deletionOf(t, admin, boID).Complete {
		t.Fatal("the deletion is complete while an Uninstalled App has not confirmed")
	}

	// The Uninstalled App erases bo before it is running again.
	installNotes(t, admin, otherID)
	if got := ownedNotes(t, admin, otherURL); !slices.Equal(got, want) {
		t.Fatalf("the reinstalled App holds %+v, want %+v", got, want)
	}
	if d := deletionOf(t, admin, boID); !d.Complete {
		t.Fatalf("after every App confirmed, the deletion is %+v", d)
	}
}

func TestRestoringAnAppErasesDeletedUsersAgain(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source),
		harness.WithEnv("OLLINONE_USER_DELETION_GRACE", "2s"),
		harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s"),
		harness.WithEnv("OLLINONE_NOTICE_RETRY_MIN", "1s"))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	bo := invite(t, hub, admin, "bo", "bo's long password")
	boID := continueToApp(t, bo, openApp(t, bo)).Subject
	addNote(t, admin, notesURL, "bo's diary", boID, false)
	addNote(t, admin, notesURL, "ana's diary", "", false)
	before := takeBackup(t, admin)

	deleteUser(t, admin, "bo")
	eventually(t, time.Minute, "every App confirming", func() string {
		if !deletionOf(t, admin, boID).Complete {
			return "not complete"
		}
		return ""
	})
	want := []ownedNote{{Text: "ana's diary"}}
	if got := ownedNotes(t, admin, notesURL); !slices.Equal(got, want) {
		t.Fatalf("after bo's deletion the App holds %+v", got)
	}

	// The backup still holds bo's diary; restoring it never brings bo
	// back.
	wantStatus(t, "restoring", restoreApp(admin, before.ID, notesID), http.StatusNoContent)
	if got := ownedNotes(t, admin, notesURL); !slices.Equal(got, want) {
		t.Fatalf("after restoring, the App holds %+v, want %+v", got, want)
	}
	if d := deletionOf(t, admin, boID); !d.Complete {
		t.Fatalf("after restoring, the deletion is %+v, want confirmed again", d)
	}
}
