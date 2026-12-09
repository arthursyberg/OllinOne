//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aead.dev/minisign"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// releaseServer plays OllinOne publishing Releases: a signed JSON document
// and its signature.
type releaseServer struct {
	pub      minisign.PublicKey
	key      minisign.PrivateKey
	mu       sync.Mutex
	manifest []byte
	srv      *httptest.Server
}

func newReleaseServer(t *testing.T) *releaseServer {
	pub, key, err := minisign.GenerateEdDSAKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rs := &releaseServer{pub: pub, key: key}
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		switch r.URL.Path {
		case "/release.json":
			w.Write(rs.manifest)
		case "/release.json.minisig":
			w.Write(minisign.Sign(rs.key, rs.manifest))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(rs.srv.Close)
	return rs
}

func (rs *releaseServer) publish(t *testing.T, version, hubImage string) {
	b, err := json.Marshal(map[string]any{"release": version, "notes": "Fixes for " + version,
		"images": map[string]string{"hub": hubImage}})
	if err != nil {
		t.Fatal(err)
	}
	rs.mu.Lock()
	rs.manifest = b
	rs.mu.Unlock()
}

// registry is a throwaway container registry, so Release images can be
// pinned by digest and pulled like real ones.
type registry struct{ addr string }

func startRegistry(t *testing.T) *registry {
	t.Helper()
	name := "ollinone-it-registry-" + randomSuffix(t)
	run(t, "docker", "run", "--detach", "--name", name, "--publish", "127.0.0.1::5000", "registry:3")
	t.Cleanup(func() { exec.Command("docker", "rm", "--force", "--volumes", name).Run() })
	addr := strings.TrimSpace(run(t, "docker", "port", name, "5000"))
	return &registry{addr: strings.Split(addr, "\n")[0]}
}

// push publishes a local image and returns it pinned by digest.
func (r *registry) push(t *testing.T, image, name string) string {
	t.Helper()
	ref := r.addr + "/" + name
	run(t, "docker", "tag", image, ref)
	var err error
	for range 20 { // the registry may still be starting
		if _, err = runErr("docker", "push", "--quiet", ref); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec.Command("docker", "image", "rm", "--force", ref).Run() })
	for _, d := range strings.Fields(run(t, "docker", "image", "inspect", "--format", `{{join .RepoDigests " "}}`, ref)) {
		if strings.HasPrefix(d, r.addr+"/") {
			return d
		}
	}
	t.Fatalf("no digest for %s", ref)
	return ""
}

// core runs ollinone-update against a Hub stack the way the Core's nightly
// timer runs it against the Core's platform.
type core struct {
	bin, dir string
	hub      *harness.Hub
	releases *releaseServer
}

var (
	updaterOnce sync.Once
	updaterBin  string
	updaterErr  error
)

func newCore(t *testing.T, hub *harness.Hub, dir string, releases *releaseServer) *core {
	t.Helper()
	updaterOnce.Do(func() {
		updaterBin = filepath.Join(os.TempDir(), "ollinone-update-it-"+randomSuffix(t))
		cleanups = append(cleanups, func() { os.Remove(updaterBin) })
		_, updaterErr = runErr("go", "build", "-C", filepath.Join(harness.RepoRoot(), "core", "updater"),
			"-o", updaterBin, "./cmd/ollinone-update")
	})
	if updaterErr != nil {
		t.Fatal(updaterErr)
	}
	return &core{bin: updaterBin, dir: dir, hub: hub, releases: releases}
}

func (c *core) update(t *testing.T) {
	t.Helper()
	cmd := exec.Command(c.bin)
	cmd.Env = append(c.hub.ComposeEnv(),
		"OLLINONE_RELEASE_URL="+c.releases.srv.URL+"/release.json",
		"OLLINONE_RELEASE_KEY="+c.releases.pub.String(),
		"OLLINONE_COMPOSE=docker compose",
		"OLLINONE_COMPOSE_PROJECT="+c.hub.Project(),
		"OLLINONE_PLATFORM_DIR="+filepath.Join(harness.RepoRoot(), "deploy"),
		"OLLINONE_RELEASE_ENV="+filepath.Join(c.dir, "release.env"),
		"OLLINONE_UPDATE_STATUS="+filepath.Join(c.dir, "core", "updates.json"),
		"OLLINONE_UPDATE_DIR="+filepath.Join(c.dir, "update"),
		"OLLINONE_UPDATE_WAIT=90s",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ollinone-update: %v\n%s", err, out)
	}
	// The Core's updater recreates Caddy from compose.yaml alone, which
	// does not publish the Tunnel listener the edge clients need.
	c.hub.PublishTunnelPort(t)
	c.hub.WaitReady(t)
}

type updatesBody struct {
	Release    *string `json:"release"`
	CheckedAt  *string `json:"checkedAt"`
	CheckError string  `json:"checkError"`
	History    []struct {
		From, To, Notes, Outcome, Reason string
	} `json:"history"`
}

type alertsBody struct {
	Alerts []struct {
		Kind, Subject, Message string
	} `json:"alerts"`
}

func TestTheCoreUpdatesItselfAndRollsBackAReleaseThatFailsToStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	coreDir := filepath.Join(dir, "core")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { // the Hub runs as another user
		t.Fatal(err)
	}
	hub := harness.Start(t, harness.WithEnv("OLLINONE_CORE_DIR", coreDir), harness.WithEnv("OLLINONE_CHECK_INTERVAL", "1s"))
	admin := setUpAdminWithSecondFactor(t, hub, "ana").client

	var u updatesBody
	r := admin.Get("/api/v1/updates")
	wantStatus(t, "updates before the first check", r, http.StatusOK)
	r.JSON(t, &u)
	if u.Release != nil || u.CheckedAt != nil || len(u.History) != 0 {
		t.Fatalf("before any check: %s", r.Body)
	}

	reg := startRegistry(t)
	good := reg.push(t, hub.Image(t), "ollinone/hub:good")
	broken := reg.push(t, buildBrokenHub(t, hub.Image(t)), "ollinone/hub:broken")
	releases := newReleaseServer(t)
	c := newCore(t, hub, dir, releases)

	// A healthy Release replaces the running Hub.
	releases.publish(t, "1.0.0", good)
	c.update(t)
	r = admin.Get("/api/v1/updates")
	wantStatus(t, "updates after 1.0.0", r, http.StatusOK)
	r.JSON(t, &u)
	if u.Release == nil || *u.Release != "1.0.0" || len(u.History) != 1 || u.History[0].Outcome != "updated" ||
		u.History[0].Notes != "Fixes for 1.0.0" || u.CheckedAt == nil || u.CheckError != "" {
		t.Fatalf("after updating to 1.0.0: %s", r.Body)
	}

	// Something an Admin changes after the update must still be there after
	// a later update is rolled back.
	r = admin.Post("/api/v1/invites", nil)
	wantStatus(t, "invite after 1.0.0", r, http.StatusCreated)
	var inv struct {
		ID int64 `json:"id"`
	}
	r.JSON(t, &inv)

	// A Release whose Hub never becomes healthy is rolled back.
	releases.publish(t, "1.1.0", broken)
	c.update(t)
	r = admin.Get("/api/v1/updates")
	wantStatus(t, "updates after 1.1.0", r, http.StatusOK)
	r.JSON(t, &u)
	if u.Release == nil || *u.Release != "1.0.0" || len(u.History) != 2 || u.History[0].Outcome != "rolled-back" ||
		u.History[0].From != "1.0.0" || u.History[0].To != "1.1.0" || u.History[0].Reason == "" {
		t.Fatalf("after 1.1.0 failed: %s", r.Body)
	}
	r = admin.Get("/api/v1/invites")
	wantStatus(t, "invites after the rollback", r, http.StatusOK)
	if !strings.Contains(string(r.Body), fmt.Sprintf(`"id":%d,`, inv.ID)) {
		t.Errorf("the invite made before the failed update is gone: %s", r.Body)
	}

	// The rollback shows in the Alerts list...
	a := waitForAlerts(t, admin, func(a alertsBody) bool { return len(a.Alerts) > 0 })
	if len(a.Alerts) != 1 || a.Alerts[0].Kind != "update_rolled_back" || a.Alerts[0].Subject != "1.1.0" ||
		!strings.Contains(a.Alerts[0].Message, "1.0.0") {
		t.Fatalf("alerts after the rollback: %+v", a)
	}

	// The failed version is not tried again.
	c.update(t)
	r = admin.Get("/api/v1/updates")
	r.JSON(t, &u)
	if len(u.History) != 2 {
		t.Errorf("1.1.0 was tried again: %s", r.Body)
	}

	// ...until a newer Release installs.
	releases.publish(t, "1.2.0", good)
	c.update(t)
	waitForAlerts(t, admin, func(a alertsBody) bool { return len(a.Alerts) == 0 })
}

// waitForAlerts reads the Alerts list until done says it is as expected.
func waitForAlerts(t *testing.T, admin *harness.Client, done func(alertsBody) bool) alertsBody {
	t.Helper()
	var a alertsBody
	var body []byte
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		r := admin.Get("/api/v1/alerts")
		wantStatus(t, "alerts", r, http.StatusOK)
		a = alertsBody{}
		r.JSON(t, &a)
		body = r.Body
		if done(a) {
			return a
		}
	}
	t.Fatalf("alerts never got as expected: %s", body)
	return a
}

func TestUpdatesAndAlertsAreForAdminsOnly(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)
	admin := setUpAdminWithSecondFactor(t, hub, "ana")
	user := invite(t, hub, admin.client, "ben", "a long user password")
	for _, path := range []string{"/api/v1/updates", "/api/v1/alerts"} {
		wantError(t, "User reads "+path, user.Get(path), http.StatusForbidden, "admin_only")
		wantError(t, "anonymous reads "+path, hub.Client(t).Get(path), http.StatusUnauthorized, "not_signed_in")
	}
}

// buildBrokenHub builds a Hub image that exits as soon as it starts.
func buildBrokenHub(t *testing.T, base string) string {
	t.Helper()
	tag := "ollinone-hub-broken-it:" + randomSuffix(t)
	cmd := exec.Command("docker", "build", "--quiet", "--tag", tag, "-")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("FROM %s\nENTRYPOINT [\"/bin/false\"]\n", base))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building a broken Hub: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "image", "rm", "--force", tag).Run() })
	return tag
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := runErr(name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runErr(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out), nil
}

func randomSuffix(t *testing.T) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", b)
}
