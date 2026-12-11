package harness

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Fixture App variants. FixtureOK is the working fixture App; FixtureCrash
// is the same App built to write a note and exit at start, so its install
// fails after its database, network and container exist.
const (
	FixtureOK    = "ok"
	FixtureCrash = "crash"
)

// FixtureApp is a fixture App Package to put in a Source.
type FixtureApp struct {
	// Name is the folder under test/fixtures/apps (such as "notes").
	Name string
	// Variant is FixtureOK or FixtureCrash.
	Variant string
	// Edit, if set, changes the manifest text before it is served, for
	// example to make the package fail the checker.
	Edit func(manifest string) string
	// Labels, if set, are Docker labels the App's image carries. Docker
	// copies an image's labels onto its containers.
	Labels map[string]string
}

var (
	fixturesOnce sync.Once
	fixtureRefs  map[string]string // "<name>/<variant>" → image@sha256:…
	fixturesErr  error
	registryName string
	fixtureTags  []string
)

// fixtureImage returns the digest-pinned reference of a fixture App's
// image, building and pushing every fixture image to a throwaway local
// registry once per test binary.
func fixtureImage(t testing.TB, name, variant string) string {
	t.Helper()
	fixturesOnce.Do(func() { fixturesErr = buildFixtures() })
	if fixturesErr != nil {
		t.Fatalf("building fixture Apps: %v", fixturesErr)
	}
	ref, ok := fixtureRefs[name+"/"+variant]
	if !ok {
		t.Fatalf("no fixture App %s (%s)", name, variant)
	}
	return ref
}

func buildFixtures() error {
	root := RepoRoot()
	registryName = "ollinone-it-registry-" + randomHex(6)
	if err := run(root, nil, "docker", "run", "--detach", "--name", registryName,
		"--publish", "127.0.0.1::5000", "registry:3"); err != nil {
		return err
	}
	var addr string
	for range 50 {
		out, err := exec.Command("docker", "port", registryName, "5000").Output()
		addr = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		if err == nil && addr != "" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if addr == "" {
		return fmt.Errorf("the fixture registry published no port")
	}

	fixtureRefs = map[string]string{}
	apps, err := os.ReadDir(filepath.Join(root, "test", "fixtures", "apps"))
	if err != nil {
		return err
	}
	env := append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	for _, app := range apps {
		dir := filepath.Join(root, "test", "fixtures", "apps", app.Name())
		bin := filepath.Join(dir, app.Name())
		if err := run(root, env, "go", "build", "-trimpath", "-o", bin, "./test/fixtures/apps/"+app.Name()); err != nil {
			return err
		}
		defer os.Remove(bin)
		for _, variant := range []string{FixtureOK, FixtureCrash} {
			repo := addr + "/ollinone-fixture-" + app.Name() + "-" + variant
			tag := repo + ":" + randomHex(6)
			if err := run(dir, nil, "docker", "build", "--quiet", "--build-arg", "FIXTURE_MODE="+variant, "--tag", tag, "."); err != nil {
				return err
			}
			fixtureTags = append(fixtureTags, tag)
			ref, err := pushFixture(dir, repo, tag)
			if err != nil {
				return err
			}
			fixtureRefs[app.Name()+"/"+variant] = ref
		}
	}
	return nil
}

// pushFixture pushes tag, an image of repo, to the fixture registry and
// returns its digest-pinned reference.
func pushFixture(dir, repo, tag string) (string, error) {
	if err := waitForRegistry(dir, tag); err != nil {
		return "", err
	}
	out, err := exec.Command("docker", "image", "inspect", "--format", "{{range .RepoDigests}}{{println .}}{{end}}", tag).Output()
	if err != nil {
		return "", fmt.Errorf("inspecting %s: %v", tag, err)
	}
	for _, d := range strings.Fields(string(out)) {
		if strings.HasPrefix(d, repo+"@sha256:") {
			return d, nil
		}
	}
	return "", fmt.Errorf("%s has no digest from the fixture registry: %q", tag, out)
}

// labelledImage makes the fixture image ref again with labels added and
// returns the digest-pinned reference of the result.
func labelledImage(t testing.TB, ref string, labels map[string]string) string {
	t.Helper()
	repo, _, _ := strings.Cut(ref, "@")
	repo += "-labelled"
	tag := repo + ":" + randomHex(6)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM "+ref+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"build", "--quiet", "--tag", tag}
	for k, v := range labels {
		args = append(args, "--label", k+"="+v)
	}
	if err := run(dir, nil, "docker", append(args, ".")...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", "--force", tag).Run() })
	pinned, err := pushFixture(dir, repo, tag)
	if err != nil {
		t.Fatal(err)
	}
	return pinned
}

// waitForRegistry pushes tag, retrying while the registry starts.
func waitForRegistry(dir, tag string) error {
	var err error
	for range 30 {
		if err = run(dir, nil, "docker", "push", "--quiet", tag); err == nil {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return err
}

func cleanupFixtures() {
	for _, tag := range fixtureTags {
		_ = exec.Command("docker", "image", "rm", "--force", tag).Run()
	}
	if registryName != "" {
		_ = exec.Command("docker", "rm", "--force", "--volumes", registryName).Run()
	}
}

// FixtureSource builds a Source Git repository holding the given fixture
// App Packages (perhaps none), each with the digest of its freshly built image, in a
// temporary folder, and returns the repository's path. Serve it to a Hub
// with WithOfficialSource.
func FixtureSource(t testing.TB, apps ...FixtureApp) string {
	t.Helper()
	// Not t.TempDir: the Hub runs as its own user and must be able to
	// read the repository, and t.TempDir's parent is private.
	dir, err := os.MkdirTemp("", "ollinone-source-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := git.PlainInit(dir, false); err != nil {
		t.Fatal(err)
	}
	// The repository proper: the Hub reads Sources on its disk as bare
	// repositories.
	source := filepath.Join(dir, ".git")
	PublishToSource(t, source, apps...)
	return source
}

// PublishToSource replaces the App Packages in a Source made by
// FixtureSource with apps, as a new commit. The Hub sees the change once
// it refreshes the Source.
func PublishToSource(t testing.TB, source string, apps ...FixtureApp) {
	t.Helper()
	dir := filepath.Dir(source)
	if err := os.RemoveAll(filepath.Join(dir, "apps")); err != nil {
		t.Fatal(err)
	}
	for i, app := range apps {
		src := filepath.Join(RepoRoot(), "test", "fixtures", "apps", app.Name)
		dst := filepath.Join(dir, "apps", fmt.Sprintf("%s-%d", app.Name, i))
		if err := copyPackage(src, dst); err != nil {
			t.Fatalf("copying fixture App %s: %v", app.Name, err)
		}
		manifestPath := filepath.Join(dst, "ollinone.yaml")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		image := fixtureImage(t, app.Name, app.Variant)
		if len(app.Labels) > 0 {
			image = labelledImage(t, image, app.Labels)
		}
		manifest := strings.ReplaceAll(string(raw), "{{IMAGE}}", image)
		if app.Edit != nil {
			manifest = app.Edit(manifest)
		}
		if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := commitAll(dir); err != nil {
		t.Fatalf("committing fixture Source: %v", err)
	}
	// go-git writes objects readable only by their owner; the Hub reads
	// them as another user.
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if d.IsDir() {
			mode = 0o755
		}
		return os.Chmod(path, mode)
	}); err != nil {
		t.Fatal(err)
	}
}

// copyPackage copies an App Package's files: everything but Go sources,
// the Dockerfile and built binaries.
func copyPackage(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if strings.HasSuffix(path, ".go") || d.Name() == "Dockerfile" || rel == filepath.Base(src) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func commitAll(dir string) error {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return err
	}
	wt, err := r.Worktree()
	if err != nil {
		return err
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return err
	}
	_, err = wt.Commit("Fixture Source", &git.CommitOptions{
		// A Source may list no Apps yet.
		AllowEmptyCommits: true,
		Author:            &object.Signature{Name: "OllinOne tests", Email: "tests@ollinone.invalid", When: time.Now()},
	})
	return err
}
