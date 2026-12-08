//go:build integration

package integration

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

type setupStatus struct {
	Open        bool `json:"open"`
	HomeNetwork bool `json:"homeNetwork"`
}

type setupStarted struct {
	SetupToken  string `json:"setupToken"`
	RecoveryKit struct {
		RecoveryCode string `json:"recoveryCode"`
		BackupKey    string `json:"backupKey"`
	} `json:"recoveryKit"`
}

type apiError struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func errorCode(t *testing.T, r *harness.Response) string {
	t.Helper()
	var e apiError
	r.JSON(t, &e)
	return e.Error.Code
}

func TestFirstRunSetupCreatesTheFirstAdminAndRecoveryKit(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	c := hub.Client(t)

	var status setupStatus
	c.Get("/api/v1/setup").JSON(t, &status)
	if !status.Open || !status.HomeNetwork {
		t.Fatalf("fresh Hub setup status = %+v, want open from the home network", status)
	}

	resp := c.Post("/api/v1/setup", map[string]string{"username": "ana", "password": "correct horse battery"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("start setup: %s %s", resp.Status, resp.Body)
	}
	var started setupStarted
	resp.JSON(t, &started)
	if started.SetupToken == "" || len(started.RecoveryKit.RecoveryCode) < 20 {
		t.Fatalf("setup did not hand out a token and a Recovery Kit: %s", resp.Body)
	}

	// The Admin cannot sign in before setup is finished.
	if r := c.Post("/api/v1/session", map[string]string{"username": "ana", "password": "correct horse battery"}); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sign in before setup finished: %s", r.Status)
	}

	// Setup refuses to finish until the Admin confirms the Recovery Kit by
	// typing its recovery code back.
	r := c.Post("/api/v1/setup/complete", map[string]string{"setupToken": started.SetupToken})
	if r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "recovery_kit_not_confirmed" {
		t.Fatalf("finish without confirming the Recovery Kit: %s %s", r.Status, r.Body)
	}
	r = c.Post("/api/v1/setup/complete", map[string]string{"setupToken": started.SetupToken, "recoveryCode": "WRONG-CODE"})
	if r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "recovery_kit_not_confirmed" {
		t.Fatalf("finish with a wrong recovery code: %s %s", r.Status, r.Body)
	}

	r = c.Post("/api/v1/setup/complete", map[string]string{
		"setupToken":   started.SetupToken,
		"recoveryCode": started.RecoveryKit.RecoveryCode,
	})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("finish setup: %s %s", r.Status, r.Body)
	}

	// Finishing setup signs the first Admin in.
	var me sessionInfo
	c.Get("/api/v1/session").JSON(t, &me)
	if me.User.Username != "ana" || me.User.Role != "admin" {
		t.Fatalf("after setup, session = %+v, want Admin ana", me)
	}

	// Setup is closed for good once the first Admin exists.
	c.Get("/api/v1/setup").JSON(t, &status)
	if status.Open {
		t.Fatal("setup still open after the first Admin exists")
	}
	other := hub.Client(t)
	r = other.Post("/api/v1/setup", map[string]string{"username": "mallory", "password": "another long password"})
	if r.StatusCode != http.StatusConflict || errorCode(t, r) != "setup_completed" {
		t.Fatalf("second setup: %s %s", r.Status, r.Body)
	}
}

type sessionInfo struct {
	User struct {
		Username     string `json:"username"`
		Role         string `json:"role"`
		SecondFactor bool   `json:"secondFactor"`
	} `json:"user"`
}

func TestFirstRunSetupIsOnlyReachableFromTheHomeNetwork(t *testing.T) {
	t.Parallel()
	// Count only a documentation range as home, so this test's own
	// address (Docker's bridge gateway, a private address) is outside it.
	hub := harness.Start(t, harness.WithEnv("OLLINONE_HOME_NETWORKS", "192.0.2.0/24"))
	c := hub.Client(t)

	var status setupStatus
	c.Get("/api/v1/setup").JSON(t, &status)
	if !status.Open || status.HomeNetwork {
		t.Fatalf("setup status from outside = %+v, want open but not home network", status)
	}
	r := c.Post("/api/v1/setup", map[string]string{"username": "ana", "password": "correct horse battery"})
	if r.StatusCode != http.StatusForbidden || errorCode(t, r) != "not_home_network" {
		t.Fatalf("setup from outside the home network: %s %s", r.Status, r.Body)
	}
	r = c.Post("/api/v1/setup/complete", map[string]string{"setupToken": "x", "recoveryCode": "y"})
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("finishing setup from outside the home network: %s %s", r.Status, r.Body)
	}
}

func TestClientCannotClaimAHomeAddress(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t, harness.WithEnv("OLLINONE_HOME_NETWORKS", "192.0.2.0/24"))
	c := hub.Client(t)
	req := map[string]string{"username": "ana", "password": "correct horse battery"}
	r := c.DoWithHeaders(http.MethodPost, "/api/v1/setup", req, http.Header{"X-Forwarded-For": {"192.0.2.10"}})
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("setup with a spoofed X-Forwarded-For: %s %s", r.Status, r.Body)
	}
}

func TestRecoveryKitHoldsTheDiskRecoveryKeyOnACore(t *testing.T) {
	t.Parallel()
	// What the Core installer leaves for the Hub on an encrypted disk.
	const diskKey = "123456-234567-345678-456789-567890-678901-789012-890123"
	coreDir := t.TempDir()
	if err := os.Chmod(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "disk-recovery-key"), []byte(diskKey+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub := harness.Start(t, harness.WithEnv("OLLINONE_CORE_DIR", coreDir))
	c := hub.Client(t)

	r := c.Post("/api/v1/setup", map[string]string{"username": "ana", "password": "correct horse battery"})
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("start setup: %s %s", r.Status, r.Body)
	}
	var started struct {
		RecoveryKit struct {
			RecoveryCode    string `json:"recoveryCode"`
			DiskRecoveryKey string `json:"diskRecoveryKey"`
		} `json:"recoveryKit"`
	}
	r.JSON(t, &started)
	if started.RecoveryKit.DiskRecoveryKey != diskKey || started.RecoveryKit.RecoveryCode == "" {
		t.Fatalf("Recovery Kit = %s, want the recovery code and the disk recovery key", r.Body)
	}
}
