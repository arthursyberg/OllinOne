package updater

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aead.dev/minisign"
)

const (
	hubV1 = "registry.example/ollinone/hub@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	hubV2 = "registry.example/ollinone/hub@sha256:2222222222222222222222222222222222222222222222222222222222222222"
	hubV3 = "registry.example/ollinone/hub@sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

// publisher plays OllinOne: it serves a signed Release over HTTP.
type publisher struct {
	key      minisign.PrivateKey
	pub      minisign.PublicKey
	manifest []byte
	sig      []byte
	srv      *httptest.Server
	requests []*http.Request
}

func newPublisher(t *testing.T) *publisher {
	t.Helper()
	pub, key, err := minisign.GenerateEdDSAKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &publisher{key: key, pub: pub}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests = append(p.requests, r)
		switch r.URL.Path {
		case "/stable/release.json":
			w.Write(p.manifest)
		case "/stable/release.json.minisig":
			w.Write(p.sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *publisher) publish(t *testing.T, version string, images map[string]string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"release": version, "notes": "Release " + version, "images": images})
	if err != nil {
		t.Fatal(err)
	}
	p.manifest = b
	p.sig = minisign.Sign(p.key, b)
}

func (p *publisher) url() string { return p.srv.URL + "/stable/release.json" }

// fakePlatform stands in for the Core's containers. A Release whose hub
// image is in broken does not start.
type fakePlatform struct {
	running        map[string]string
	pulled         []string
	broken         map[string]bool
	unpullable     map[string]bool
	saved          int
	restored       int
	rollbackBroken bool
	// cut, if set, is called as Start or Rollback begins: the Core
	// shutting down mid-update.
	cutStart, cutRollback func()
}

func newFakePlatform() *fakePlatform {
	return &fakePlatform{running: map[string]string{}, broken: map[string]bool{}, unpullable: map[string]bool{}}
}

func (f *fakePlatform) Pull(_ context.Context, images map[string]string) error {
	for _, img := range images {
		if f.unpullable[img] {
			return errors.New("manifest unknown")
		}
		f.pulled = append(f.pulled, img)
	}
	return nil
}

func (f *fakePlatform) SaveHubDatabase(context.Context) error { f.saved++; return nil }

func (f *fakePlatform) Start(ctx context.Context, images map[string]string) error {
	f.running = images
	if f.cutStart != nil {
		f.cutStart()
		return ctx.Err()
	}
	if f.broken[images["hub"]] {
		return errors.New("container ollinone-hub-1 exited (1)")
	}
	return nil
}

func (f *fakePlatform) Rollback(ctx context.Context, images map[string]string) error {
	if f.cutRollback != nil {
		f.cutRollback()
		return ctx.Err()
	}
	if f.rollbackBroken {
		return errors.New("postgres did not start")
	}
	f.restored++
	f.running = images
	return nil
}

type fixture struct {
	pub      *publisher
	platform *fakePlatform
	dir      string
	now      time.Time
}

func newFixture(t *testing.T) *fixture {
	return &fixture{pub: newPublisher(t), platform: newFakePlatform(), dir: t.TempDir(),
		now: time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)}
}

func (f *fixture) updater() *Updater {
	return &Updater{
		ReleaseURL: f.pub.url(),
		ReleaseKey: &f.pub.pub,
		Platform:   f.platform,
		ReleaseEnv: filepath.Join(f.dir, "release.env"),
		StatusFile: filepath.Join(f.dir, "updates.json"),
		Now:        func() time.Time { return f.now },
	}
}

func (f *fixture) run(t *testing.T) {
	t.Helper()
	if err := f.updater().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	f.now = f.now.Add(24 * time.Hour)
}

func (f *fixture) status(t *testing.T) Status {
	t.Helper()
	s, err := ReadStatus(filepath.Join(f.dir, "updates.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFirstCheckMovesTheCoreToThePublishedRelease(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})

	f.run(t)

	if got := f.platform.running["hub"]; got != hubV1 {
		t.Fatalf("running hub = %q, want %q", got, hubV1)
	}
	s := f.status(t)
	if s.Release != "1.0.0" {
		t.Errorf("status release = %q, want 1.0.0", s.Release)
	}
	if len(s.History) != 1 || s.History[0].Outcome != OutcomeUpdated || s.History[0].To != "1.0.0" || s.History[0].Notes != "Release 1.0.0" {
		t.Errorf("history = %+v, want one update to 1.0.0", s.History)
	}
	if f.platform.saved != 1 {
		t.Errorf("Hub database saved %d times before updating, want 1", f.platform.saved)
	}
}

func TestTheRunningReleaseSurvivesARestartOfTheUpdater(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)

	f.platform = newFakePlatform() // a later run, after a reboot
	f.run(t)

	if len(f.platform.pulled) != 0 {
		t.Errorf("pulled %v although 1.0.0 is already running", f.platform.pulled)
	}
	if s := f.status(t); len(s.History) != 1 || !s.CheckedAt.Equal(f.now.Add(-24*time.Hour)) {
		t.Errorf("status = %+v, want one update and a check at the second run", s)
	}
	env, _ := os.ReadFile(filepath.Join(f.dir, "release.env"))
	if !strings.Contains(string(env), "OLLINONE_HUB_IMAGE="+hubV1) || !strings.Contains(string(env), "OLLINONE_RELEASE=1.0.0") {
		t.Errorf("release.env = %q, want 1.0.0's hub image", env)
	}
}

func TestANewerReleaseReplacesTheRunningOne(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})
	f.run(t)

	if got := f.platform.running["hub"]; got != hubV2 {
		t.Fatalf("running hub = %q, want %q", got, hubV2)
	}
	s := f.status(t)
	if s.Release != "1.1.0" || len(s.History) != 2 || s.History[0].From != "1.0.0" || s.History[0].To != "1.1.0" {
		t.Errorf("status = %+v, want newest first: 1.0.0 → 1.1.0", s)
	}
}

func TestAReleaseThatFailsToStartIsRolledBackAndNotRetried(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.platform.broken[hubV2] = true
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})

	f.run(t)

	if got := f.platform.running["hub"]; got != hubV1 {
		t.Fatalf("running hub = %q after a failed update, want %q back", got, hubV1)
	}
	if f.platform.restored != 1 {
		t.Errorf("Hub database restored %d times, want 1", f.platform.restored)
	}
	s := f.status(t)
	last := s.History[0]
	if s.Release != "1.0.0" || last.Outcome != OutcomeRolledBack || last.To != "1.1.0" || !strings.Contains(last.Reason, "exited (1)") {
		t.Errorf("status = %+v, want 1.1.0 rolled back to 1.0.0 with the reason", s)
	}

	pulls := len(f.platform.pulled)
	f.run(t)
	if len(f.platform.pulled) != pulls || len(f.status(t).History) != 2 {
		t.Errorf("1.1.0 was tried again after rolling back")
	}

	f.pub.publish(t, "1.1.1", map[string]string{"hub": hubV3})
	f.run(t)
	if got := f.platform.running["hub"]; got != hubV3 {
		t.Errorf("running hub = %q, want the fixed release 1.1.1", got)
	}
}

func TestAFailedRollbackIsRecorded(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.platform.broken[hubV2] = true
	f.platform.rollbackBroken = true
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})

	if err := f.updater().Run(context.Background()); err == nil {
		t.Error("Run succeeded although the rollback failed")
	}
	if last := f.status(t).History[0]; last.Outcome != OutcomeRollbackFailed || !strings.Contains(last.Reason, "postgres did not start") {
		t.Errorf("last update = %+v, want rollback-failed with the reason", last)
	}
}

func TestOnlyReleasesSignedByOllinOneAreApplied(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.pub.manifest = []byte(strings.Replace(string(f.pub.manifest), "1111", "6666", 1))

	if err := f.updater().Run(context.Background()); err == nil {
		t.Fatal("Run accepted a tampered release")
	}
	if len(f.platform.pulled) != 0 || len(f.platform.running) != 0 {
		t.Errorf("platform changed for a tampered release: pulled %v", f.platform.pulled)
	}
	if s := f.status(t); !strings.Contains(s.CheckError, "signature") || len(s.History) != 0 {
		t.Errorf("status = %+v, want a signature check error and no history", s)
	}
}

func TestAnOlderOrUnpinnedReleaseIsRefused(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})
	f.run(t)

	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	if got := f.platform.running["hub"]; got != hubV2 {
		t.Errorf("an older signed release replaced the running one: %q", got)
	}

	f.pub.publish(t, "2.0.0", map[string]string{"hub": "registry.example/ollinone/hub:latest"})
	if err := f.updater().Run(context.Background()); err == nil || !strings.Contains(f.status(t).CheckError, "digest") {
		t.Errorf("an image not pinned by digest was accepted (err %v)", err)
	}

	f.pub.publish(t, "2.0.0", map[string]string{"redis": hubV3})
	if err := f.updater().Run(context.Background()); err == nil {
		t.Error("a release naming an unknown platform service was accepted")
	}
}

func TestADownloadFailureLeavesTheCoreAsItWasAndIsRetried(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.platform.unpullable[hubV2] = true
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})

	if err := f.updater().Run(context.Background()); err == nil {
		t.Fatal("Run succeeded although the images could not be downloaded")
	}
	if s := f.status(t); s.Release != "1.0.0" || len(s.History) != 1 || !strings.Contains(s.CheckError, "manifest unknown") {
		t.Errorf("status = %+v, want 1.0.0 still, no new history, the download error", s)
	}

	delete(f.platform.unpullable, hubV2)
	f.run(t)
	if s := f.status(t); s.Release != "1.1.0" || s.CheckError != "" {
		t.Errorf("status = %+v, want 1.1.0 once the download works", s)
	}
}

func TestTheCheckSendsNothingAboutTheCore(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.run(t)

	for _, r := range f.pub.requests {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("request %s %s carries more than a plain GET", r.Method, r.URL)
		}
		if ua := r.Header.Get("User-Agent"); ua != "OllinOne" {
			t.Errorf("User-Agent = %q, want the bare %q", ua, "OllinOne")
		}
	}
}

func TestUpdatesAreOffUntilAReleaseAddressAndKeyAreSet(t *testing.T) {
	f := newFixture(t)
	u := f.updater()
	u.ReleaseURL, u.ReleaseKey = "", nil
	if err := u.Run(context.Background()); err != nil {
		t.Fatalf("Run failed without a release address, which is how Cores are built for now: %v", err)
	}
	if len(f.platform.pulled) != 0 {
		t.Error("pulled images without a release address")
	}
	if s := f.status(t); !strings.Contains(s.CheckError, "not set up") {
		t.Errorf("check error = %q, want it to say updates are not set up", s.CheckError)
	}
}

func TestAnUpdateCutShortWhileStartingIsFinishedByTheNextRun(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})
	f.platform.broken[hubV2] = true
	ctx, cancel := context.WithCancel(context.Background())
	f.platform.cutStart = cancel
	if err := f.updater().Run(ctx); err == nil {
		t.Fatal("an interrupted update reported success")
	}
	if s := f.status(t); len(s.History) != 1 || s.Pending == nil {
		t.Fatalf("status = %+v, want 1.1.0 pending", s)
	}

	f.platform.cutStart = nil
	f.run(t)

	if got := f.platform.running["hub"]; got != hubV1 {
		t.Errorf("running hub = %q, want 1.0.0's back: 1.1.0 never got healthy", got)
	}
	s := f.status(t)
	if s.Pending != nil || s.Release != "1.0.0" || s.History[0].Outcome != OutcomeRolledBack || s.History[0].To != "1.1.0" {
		t.Errorf("status = %+v, want 1.1.0 rolled back", s)
	}
	if f.platform.saved != 2 || f.platform.restored != 1 {
		t.Errorf("database saved %d, restored %d times; want 2 and 1 (no new save over the good one)", f.platform.saved, f.platform.restored)
	}
}

func TestARollbackCutShortIsFinishedByTheNextRun(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	f.run(t)
	f.pub.publish(t, "1.1.0", map[string]string{"hub": hubV2})
	f.platform.broken[hubV2] = true
	ctx, cancel := context.WithCancel(context.Background())
	f.platform.cutRollback = cancel
	if err := f.updater().Run(ctx); err == nil {
		t.Fatal("an interrupted rollback reported success")
	}
	env, _ := os.ReadFile(filepath.Join(f.dir, "release.env"))
	if !strings.Contains(string(env), hubV1) {
		t.Errorf("release.env = %q mid-rollback, want 1.0.0's images so a reboot starts them", env)
	}

	f.platform.cutRollback = nil
	f.run(t)

	s := f.status(t)
	if s.Pending != nil || s.History[0].Outcome != OutcomeRolledBack || !strings.Contains(s.History[0].Reason, "exited (1)") {
		t.Errorf("status = %+v, want 1.1.0 rolled back with its reason", s)
	}
	if f.platform.saved != 2 || f.platform.restored != 1 {
		t.Errorf("database saved %d, restored %d times; want 2 and 1", f.platform.saved, f.platform.restored)
	}
	pulls := len(f.platform.pulled)
	f.run(t)
	if len(f.platform.pulled) != pulls {
		t.Error("1.1.0 was tried again")
	}
}

func TestAReleaseSignedWithAnotherKeyIsRefused(t *testing.T) {
	f := newFixture(t)
	f.pub.publish(t, "1.0.0", map[string]string{"hub": hubV1})
	_, other, err := minisign.GenerateEdDSAKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.pub.sig = minisign.Sign(other, f.pub.manifest)

	if err := f.updater().Run(context.Background()); err == nil || len(f.platform.pulled) != 0 {
		t.Fatalf("a release signed with someone else's key was applied (err %v)", err)
	}
}
