package main

import (
	"bytes"
	"strings"
	"testing"
)

const fixtures = "../../pkg/apppackage/testdata/"

func runCLI(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestAcceptsAValidPackage(t *testing.T) {
	code, out, _ := runCLI(fixtures + "valid")
	if code != 0 || !strings.Contains(out, "org.example.notes 1.2.0 passes every check") {
		t.Fatalf("code %d, output %q", code, out)
	}
}

func TestListsEveryProblemAndFails(t *testing.T) {
	code, out, _ := runCLI(fixtures + "missing-fields")
	if code != 1 {
		t.Fatalf("expected exit code 1, got %d", code)
	}
	for _, want := range []string{"id: is required", "version: \"latest\" is not a semantic version"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestComparesWithThePreviousVersion(t *testing.T) {
	code, out, _ := runCLI("-previous", fixtures+"valid", fixtures+"data-version-lowered")
	if code != 1 || !strings.Contains(out, "dataVersion: 2 is lower than 3") {
		t.Fatalf("code %d, output %q", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	if code, _, errOut := runCLI(); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}
