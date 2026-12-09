//go:build integration

package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// Real public keys, generated with ssh-keygen for these tests only. The
// fingerprints are what `ssh-keygen -lf` printed for them.
const (
	repairKey         = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAII29E3djQOXWlyXzftgzbGVim8v7V30qVvR+SEFZ2wPy ana@laptop"
	repairFingerprint = "SHA256:S0f1QnStVD2qsLcxlgLYmFGMWuO2fENangRDSG3FRKw"
	otherKey          = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBD9EaBLQj4sCrHaF02qw5N4T/GwJXnvw4zTh0XdyCBN4I/8IDHog5rmYl44Nl2oztWp14b7gYnbg/fdosuA3z+8= ec"
	otherFingerprint  = "SHA256:BEb9b0kOk0iQjhUGEUObZt0REi5QcxXpwrTZ4w1RxWY"
)

type sshKeyState struct {
	Key *struct {
		Type        string `json:"type"`
		Fingerprint string `json:"fingerprint"`
		Comment     string `json:"comment"`
	} `json:"key"`
}

type setupSSHStep struct {
	SSHKeyStep bool `json:"sshKeyStep"`
}

// finishSetup runs first-run setup up to the first Admin, signed in on the
// returned client without a second factor yet, as setup leaves them.
func finishSetup(t *testing.T, hub *harness.Hub, username string) *harness.Client {
	t.Helper()
	c := hub.SetupClient(t)
	r := c.Post("/api/v1/setup", map[string]string{"username": username, "password": "a long admin password"})
	wantStatus(t, "start setup", r, http.StatusCreated)
	var started setupStarted
	r.JSON(t, &started)
	r = c.Post("/api/v1/setup/complete", map[string]string{
		"setupToken": started.SetupToken, "recoveryCode": started.RecoveryKit.RecoveryCode})
	wantStatus(t, "finish setup", r, http.StatusOK)
	return c
}

func sshStepOpen(t *testing.T, c *harness.Client) bool {
	t.Helper()
	var s setupSSHStep
	c.Get("/api/v1/setup").JSON(t, &s)
	return s.SSHKeyStep
}

func TestSetupOffersAnSSHKeyStepThatCanBeSkipped(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	stranger := hub.Client(t)

	if sshStepOpen(t, stranger) {
		t.Fatal("the SSH step is offered before there is a first Admin")
	}
	wantError(t, "set a key before setup", stranger.Post("/api/v1/setup/ssh-key", map[string]string{"key": repairKey}),
		http.StatusUnauthorized, "not_signed_in")

	admin := finishSetup(t, hub, "ana")
	if !sshStepOpen(t, admin) {
		t.Fatal("the SSH step is not offered once the first Admin exists")
	}
	// Someone else on the network cannot take the step.
	wantError(t, "skip without signing in", stranger.Post("/api/v1/setup/ssh-key/skip", nil),
		http.StatusUnauthorized, "not_signed_in")

	wantStatus(t, "skip the SSH step", admin.Post("/api/v1/setup/ssh-key/skip", nil), http.StatusNoContent)
	if sshStepOpen(t, admin) {
		t.Fatal("the SSH step is still offered after it was skipped")
	}
	wantError(t, "set a key after skipping", admin.Post("/api/v1/setup/ssh-key", map[string]string{"key": repairKey}),
		http.StatusConflict, "ssh_key_step_taken")

	// Skipping leaves no key at all.
	turnOnSecondFactor(t, admin)
	var state sshKeyState
	admin.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key != nil {
		t.Fatalf("a skipped SSH step left a key: %+v", state.Key)
	}
}

func TestSetupRefusesAMalformedSSHKeyAndAcceptsAGoodOne(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := finishSetup(t, hub, "ana")

	r := admin.Post("/api/v1/setup/ssh-key", map[string]string{"key": "hunter2"})
	wantError(t, "set a malformed key", r, http.StatusUnprocessableEntity, "invalid_ssh_key")
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	r.JSON(t, &e)
	if e.Error.Message == "" {
		t.Fatal("a malformed key is refused without an explanation")
	}
	if !sshStepOpen(t, admin) {
		t.Fatal("a refused key closed the SSH step")
	}

	r = admin.Post("/api/v1/setup/ssh-key", map[string]string{"key": repairKey})
	wantStatus(t, "set a good key", r, http.StatusOK)
	if sshStepOpen(t, admin) {
		t.Fatal("the SSH step is still offered after a key was set")
	}

	turnOnSecondFactor(t, admin)
	var state sshKeyState
	admin.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key == nil || state.Key.Type != "ssh-ed25519" || state.Key.Fingerprint != repairFingerprint {
		t.Fatalf("key after setup = %+v", state.Key)
	}
}

func TestAdminsReplaceAndRemoveTheSSHKeyInSettings(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	c := admin.client

	var state sshKeyState
	c.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key != nil {
		t.Fatalf("a fresh Hub has a key: %+v", state.Key)
	}

	wantError(t, "set a malformed key", c.Do(http.MethodPut, "/api/v1/ssh-key", map[string]string{"key": "ssh-ed25519 nope"}),
		http.StatusUnprocessableEntity, "invalid_ssh_key")

	wantStatus(t, "add a key", c.Do(http.MethodPut, "/api/v1/ssh-key", map[string]string{"key": repairKey}), http.StatusOK)
	c.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key == nil || state.Key.Fingerprint != repairFingerprint || state.Key.Comment != "ana@laptop" {
		t.Fatalf("key = %+v", state.Key)
	}

	wantStatus(t, "replace the key", c.Do(http.MethodPut, "/api/v1/ssh-key", map[string]string{"key": otherKey}), http.StatusOK)
	c.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key == nil || state.Key.Type != "ecdsa-sha2-nistp256" || state.Key.Fingerprint != otherFingerprint {
		t.Fatalf("replaced key = %+v", state.Key)
	}

	// The key outlives a restart of the Hub.
	hub.Restart(t, "hub")
	c.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key == nil || state.Key.Fingerprint != otherFingerprint {
		t.Fatalf("key after a restart = %+v", state.Key)
	}

	wantStatus(t, "remove the key", c.Do(http.MethodDelete, "/api/v1/ssh-key", nil), http.StatusNoContent)
	c.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key != nil {
		t.Fatalf("key after removing it = %+v", state.Key)
	}

	// An Admin with a second factor is past setup: its SSH step, which
	// needs none, is over even though it was never taken.
	if sshStepOpen(t, c) {
		t.Fatal("the setup SSH step is offered after setup")
	}
	wantError(t, "take the setup step after setup", c.Post("/api/v1/setup/ssh-key/skip", nil),
		http.StatusConflict, "ssh_key_step_taken")
}

func TestOnlyAdminsSeeOrChangeTheSSHKey(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	wantStatus(t, "add a key", admin.client.Do(http.MethodPut, "/api/v1/ssh-key", map[string]string{"key": repairKey}), http.StatusOK)

	user := invite(t, hub, admin.client, "ben", "a long user password")
	stranger := hub.Client(t)
	for name, c := range map[string]*harness.Client{"a User": user, "someone signed out": stranger} {
		for _, req := range []struct {
			method string
			body   any
		}{
			{http.MethodGet, nil},
			{http.MethodPut, map[string]string{"key": otherKey}},
			{http.MethodDelete, nil},
		} {
			r := c.Do(req.method, "/api/v1/ssh-key", req.body)
			if r.StatusCode != http.StatusForbidden && r.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s /api/v1/ssh-key: %s %s", name, req.method, r.Status, r.Body)
			}
		}
		// Nor can they take the setup step, which is over.
		r := c.Post("/api/v1/setup/ssh-key", map[string]string{"key": otherKey})
		if r.StatusCode < 400 {
			t.Fatalf("%s took the setup SSH step: %s", name, r.Status)
		}
	}

	var state sshKeyState
	admin.client.Get("/api/v1/ssh-key").JSON(t, &state)
	if state.Key == nil || state.Key.Fingerprint != repairFingerprint {
		t.Fatalf("key after others tried to change it = %+v", state.Key)
	}
}

// The setup step needs no second factor, so it does not wait forever for
// an Admin who never turns one on.
func TestTheSetupSSHStepClosesAfterItsWindow(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t, harness.WithEnv("OLLINONE_SSH_SETUP_WINDOW", "3s"))
	admin := finishSetup(t, hub, "ana")
	if !sshStepOpen(t, admin) {
		t.Fatal("the SSH step is not offered right after setup")
	}
	time.Sleep(4 * time.Second)
	if sshStepOpen(t, admin) {
		t.Fatal("the SSH step is still offered after its window")
	}
	wantError(t, "set a key after the window", admin.Post("/api/v1/setup/ssh-key", map[string]string{"key": repairKey}),
		http.StatusConflict, "ssh_key_step_taken")
}
