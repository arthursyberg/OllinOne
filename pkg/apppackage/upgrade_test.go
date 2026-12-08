package apppackage_test

import (
	"testing"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func checked(t *testing.T, name string) *apppackage.Manifest {
	t.Helper()
	m, problems := apppackage.Check(fixture(name))
	if len(problems) != 0 {
		t.Fatalf("fixture %s should pass Check, got:\n%s", name, apppackage.FormatProblems(problems))
	}
	return m
}

func TestUpgradeRefusesALowerDataVersion(t *testing.T) {
	problems := apppackage.CheckUpgrade(checked(t, "valid"), checked(t, "data-version-lowered"))
	expectProblem(t, problems, "dataVersion", "lower than 3")
}

func TestUpgradeAllowsTheSameOrAHigherDataVersion(t *testing.T) {
	older := checked(t, "data-version-lowered") // dataVersion 2
	newer := checked(t, "valid")                // dataVersion 3
	for _, pair := range [][2]*apppackage.Manifest{{older, newer}, {newer, newer}} {
		if problems := apppackage.CheckUpgrade(pair[0], pair[1]); len(problems) != 0 {
			t.Fatalf("expected no problems, got:\n%s", apppackage.FormatProblems(problems))
		}
	}
}

func TestUpgradeRefusesADifferentApp(t *testing.T) {
	prev := checked(t, "valid")
	next := *prev
	next.ID = "org.example.other"
	expectProblem(t, apppackage.CheckUpgrade(prev, &next), "id", "org.example.notes")
}
