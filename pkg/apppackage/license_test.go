package apppackage_test

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// withLicense is the valid fixture App Package with its license replaced.
func withLicense(t *testing.T, license string) apppackage.Package {
	t.Helper()
	manifest, err := os.ReadFile("testdata/valid/ollinone.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"ollinone.yaml":        {Data: []byte(strings.Replace(string(manifest), "license: AGPL-3.0-only", "license: "+license, 1))},
		"icon.png":             {Data: []byte("png")},
		"screenshots/list.png": {Data: []byte("png")},
	}
}

func TestLicenseExpressions(t *testing.T) {
	for _, ok := range []string{"MIT", "MIT OR Apache-2.0", "(MIT AND BSD-3-Clause) OR GPL-3.0-only", "GPL-2.0-only WITH Classpath-exception-2.0"} {
		if _, problems := apppackage.Check(withLicense(t, ok)); len(problems) != 0 {
			t.Errorf("%q: expected no problems, got:\n%s", ok, apppackage.FormatProblems(problems))
		}
	}
	for _, bad := range []string{"MIT Apache-2.0", "MIT AND", "OR MIT", "(MIT", "MIT)", "MIT WITH", "MIT OR BUSL-1.1"} {
		_, problems := apppackage.Check(withLicense(t, `"`+bad+`"`))
		expectProblem(t, problems, "license", "")
	}
}
