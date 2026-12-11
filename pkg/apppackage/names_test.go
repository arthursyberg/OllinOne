package apppackage_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// edited is the valid fixture with old replaced by new in its manifest.
func edited(t *testing.T, old, new string) apppackage.Package {
	t.Helper()
	files := fstest.MapFS{}
	if err := fs.WalkDir(os.DirFS("testdata/valid"), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile("testdata/valid/" + p)
		files[p] = &fstest.MapFile{Data: b}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	manifest := string(files[apppackage.ManifestFile].Data)
	if !strings.Contains(manifest, old) {
		t.Fatalf("the valid fixture has no %q", old)
	}
	files[apppackage.ManifestFile].Data = []byte(strings.Replace(manifest, old, new, 1))
	return files
}

func TestCheckLimitsNameLengths(t *testing.T) {
	id := func(n int) string { return "org." + strings.Repeat("a", n-len("org.")) }
	image := func(n int) string { return strings.Repeat("w", n) }
	for _, c := range []struct{ what, old, new string }{
		{"longest id", "id: org.example.notes", "id: " + id(253)},
		{"longest image name", "- name: worker", "- name: " + image(63)},
	} {
		if _, problems := apppackage.Check(edited(t, c.old, c.new)); len(problems) != 0 {
			t.Errorf("%s refused:\n%s", c.what, apppackage.FormatProblems(problems))
		}
	}
	_, problems := apppackage.Check(edited(t, "id: org.example.notes", "id: "+id(254)))
	expectProblem(t, problems, "id", "at most 253")
	_, problems = apppackage.Check(edited(t, "- name: worker", "- name: "+image(64)))
	expectProblem(t, problems, "images[1].name", "at most 63")
}

// The App reaches its database servers as "postgres" and "redis".
func TestCheckKeepsDatabaseServersNames(t *testing.T) {
	for _, name := range []string{"postgres", "redis"} {
		_, problems := apppackage.Check(edited(t, "- name: worker", "- name: "+name))
		expectProblem(t, problems, "images[1].name", "reaches its "+name+" databases by")
	}
	// Without a redis database from the Hub, the App may run its own.
	own := strings.NewReplacer("- name: worker", "- name: redis", "    - name: cache\n      engine: redis\n", "")
	files := edited(t, "- name: worker", "- name: worker").(fstest.MapFS)
	files[apppackage.ManifestFile].Data = []byte(own.Replace(string(files[apppackage.ManifestFile].Data)))
	if _, problems := apppackage.Check(files); len(problems) != 0 {
		t.Errorf("an App's own redis refused:\n%s", apppackage.FormatProblems(problems))
	}
}
