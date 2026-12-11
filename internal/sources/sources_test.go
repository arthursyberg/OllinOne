package sources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// pkgFiles is one App Package: file path → contents.
type pkgFiles map[string]string

func manifest(id, name, category string) string {
	return strings.Join([]string{
		"id: " + id,
		"name: " + name,
		"version: 1.0.0",
		"license: MIT",
		"author: Tests",
		"description: A test App.",
		"icon: icon.png",
		"screenshots: [shots/one.png]",
		"category: " + category,
		"dataVersion: 1",
		"images:",
		"  - name: web",
		"    image: example.org/app@sha256:0f3c4a6f2b1e8d9c7a5b3e1f0d2c4b6a8e9f1d3c5b7a9e0f2d4c6b8a1e3f5d7c",
		"    web: true",
		"web: {address: " + strings.ToLower(name) + ", port: 8080, healthCheck: /healthz}",
	}, "\n")
}

func app(id, name, category string) pkgFiles {
	return pkgFiles{
		"ollinone.yaml": manifest(id, name, category),
		"icon.png":      "icon of " + name,
		"shots/one.png": "screenshot of " + name,
		"notes/README":  "not an icon or a screenshot",
	}
}

// source makes a Git repository holding the packages, one folder each,
// and returns the path the Hub reads it at.
func source(t *testing.T, pkgs ...pkgFiles) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := git.PlainInit(dir, false); err != nil {
		t.Fatal(err)
	}
	publish(t, dir, pkgs...)
	return filepath.Join(dir, ".git")
}

func publish(t *testing.T, dir string, pkgs ...pkgFiles) {
	t.Helper()
	os.RemoveAll(filepath.Join(dir, "apps"))
	for i, p := range pkgs {
		for name, body := range p {
			f := filepath.Join(dir, "apps", string(rune('a'+i)), name)
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(body, "symlink:") {
				if err := os.Symlink(strings.TrimPrefix(body, "symlink:"), f); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	wt, _ := r.Worktree()
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := wt.Commit("publish", &git.CommitOptions{
		AllowEmptyCommits: true,
		Author:            &object.Signature{Name: "t", Email: "t@example.invalid", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
}

func ids(ls []Listing) []string {
	var out []string
	for _, l := range ls {
		out = append(out, string(l.Source)+":"+l.Manifest.ID)
	}
	return out
}

func TestAnAppInBothSourcesIsListedOnceAsOfficial(t *testing.T) {
	official := source(t, app("org.example.notes", "Notes", "productivity"))
	community := source(t,
		app("org.example.notes", "Notes", "productivity"),
		app("org.example.photos", "Photos", "media"),
	)
	shop := New([]Source{{Official, official}, {Community, community}}, t.TempDir(), nil)
	got, err := shop.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids(got), " ") != "official:org.example.notes community:org.example.photos" {
		t.Fatalf("listings = %v", ids(got))
	}
	if got[0].Unreviewed() || !got[1].Unreviewed() {
		t.Fatalf("unreviewed = %v, %v; want only the Community App unreviewed", got[0].Unreviewed(), got[1].Unreviewed())
	}
}

func TestFilterBySearchCategoryAndSource(t *testing.T) {
	official := source(t, app("org.example.notes", "Notes", "productivity"))
	community := source(t,
		app("org.example.photos", "Photos", "media"),
		app("org.example.notebook", "Notebook", "Productivity"),
	)
	shop := New([]Source{{Official, official}, {Community, community}}, t.TempDir(), nil)
	all, err := shop.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    Query
		want string
	}{
		{Query{}, "official:org.example.notes community:org.example.notebook community:org.example.photos"},
		{Query{Text: " NOTE "}, "official:org.example.notes community:org.example.notebook"},
		{Query{Category: "productivity"}, "official:org.example.notes community:org.example.notebook"},
		{Query{Source: Community}, "community:org.example.notebook community:org.example.photos"},
		{Query{Text: "note", Source: Official}, "official:org.example.notes"},
		{Query{Text: "nothing"}, ""},
	} {
		if got := strings.Join(ids(Filter(all, tc.q)), " "); got != tc.want {
			t.Errorf("Filter(%+v) = %q, want %q", tc.q, got, tc.want)
		}
	}
	if got := strings.Join(Categories(all), ","); got != "media,productivity" {
		t.Errorf("Categories = %q", got)
	}
	if got := Categories(nil); got == nil || len(got) != 0 {
		t.Errorf("Categories of no listings = %#v, want an empty list", got)
	}
}

func TestFileServesOnlyTheIconAndScreenshots(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.png")
	os.WriteFile(secret, []byte("a secret"), 0o644)
	evil := app("org.example.evil", "Evil", "media")
	evil["icon.png"] = "symlink:" + secret
	shop := New([]Source{{Community, source(t, app("org.example.notes", "Notes", "productivity"), evil)}}, t.TempDir(), nil)
	ctx := context.Background()
	if _, err := shop.List(ctx); err != nil {
		t.Fatal(err)
	}

	if b, err := shop.File(ctx, "org.example.notes", "icon.png"); err != nil || string(b) != "icon of Notes" {
		t.Fatalf("icon = %q, %v", b, err)
	}
	if b, err := shop.File(ctx, "org.example.notes", "shots/one.png"); err != nil || string(b) != "screenshot of Notes" {
		t.Fatalf("screenshot = %q, %v", b, err)
	}
	for _, name := range []string{"notes/README", "ollinone.yaml", "", "../b/icon.png"} {
		if _, err := shop.File(ctx, "org.example.notes", name); !errors.Is(err, ErrNoSuchFile) {
			t.Errorf("File(%q) err = %v, want ErrNoSuchFile", name, err)
		}
	}
	if b, err := shop.File(ctx, "org.example.evil", "icon.png"); !errors.Is(err, ErrNoSuchFile) {
		t.Errorf("an icon linking out of its package = %q, %v; want ErrNoSuchFile", b, err)
	}
	if _, err := shop.File(ctx, "org.example.unlisted", "icon.png"); !errors.Is(err, ErrNotListed) {
		t.Errorf("an unlisted App's icon err = %v, want ErrNotListed", err)
	}
}

func TestRunRefreshesTheSourcesOnItsOwn(t *testing.T) {
	work := t.TempDir()
	if _, err := git.PlainInit(work, false); err != nil {
		t.Fatal(err)
	}
	publish(t, work, app("org.example.notes", "Notes", "productivity"))
	shop := New([]Source{{Community, filepath.Join(work, ".git")}}, t.TempDir(), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refreshed := make(chan struct{}, 10)
	go shop.Run(ctx, 50*time.Millisecond, func(context.Context) { refreshed <- struct{}{} })
	<-refreshed

	publish(t, work, app("org.example.notes", "Notes", "productivity"), app("org.example.photos", "Photos", "media"))
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-refreshed:
		case <-deadline:
			t.Fatal("the Shop never listed the newly published App")
		}
		if _, err := shop.Get(ctx, "org.example.photos"); err == nil {
			return
		}
	}
}

func TestCheckInReadsOnlyThatSourcesVersion(t *testing.T) {
	newer := app("org.example.notes", "Notes", "productivity")
	newer["ollinone.yaml"] = strings.Replace(newer["ollinone.yaml"], "version: 1.0.0", "version: 1.1.0", 1)
	official := source(t, app("org.example.notes", "Notes", "productivity"))
	community := source(t, newer, app("org.example.photos", "Photos", "media"))
	shop := New([]Source{{Official, official}, {Community, community}}, t.TempDir(), nil)
	ctx := context.Background()

	for _, tc := range []struct {
		source Name
		want   string
	}{{Official, "1.0.0"}, {Community, "1.1.0"}} {
		l, _, err := shop.CheckIn(ctx, "org.example.notes", tc.source)
		if err != nil {
			t.Fatal(err)
		}
		if l.Source != tc.source || l.Manifest.Version != tc.want {
			t.Fatalf("CheckIn(%s) = %s %s, want %s", tc.source, l.Source, l.Manifest.Version, tc.want)
		}
	}
	if _, _, err := shop.CheckIn(ctx, "org.example.photos", Official); !errors.Is(err, ErrNotListed) {
		t.Fatalf("CheckIn of an App the Official Source lacks: %v", err)
	}
}
