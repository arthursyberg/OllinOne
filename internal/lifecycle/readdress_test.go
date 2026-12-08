package lifecycle

import (
	"slices"
	"testing"
)

func TestWithEnvChangesOnlyTheGivenVariables(t *testing.T) {
	env := []string{"PATH=/bin", "OLLINONE_APP_URL=https://notes.hub.home.arpa", "OLLINONE_OIDC_ISSUER=https://hub.home.arpa/oidc"}
	set := map[string]string{"OLLINONE_APP_URL": "https://notes.example.com", "OLLINONE_OIDC_ISSUER": "https://hub.example.com/oidc"}
	got, changed := withEnv(env, set)
	want := []string{"PATH=/bin", "OLLINONE_APP_URL=https://notes.example.com", "OLLINONE_OIDC_ISSUER=https://hub.example.com/oidc"}
	if !changed || !slices.Equal(got, want) {
		t.Fatalf("withEnv = %v, %v", got, changed)
	}
	if _, changed := withEnv(want, set); changed {
		t.Fatal("withEnv reports a change when the variables already match")
	}
	got, changed = withEnv([]string{"PATH=/bin"}, set)
	if !changed || !slices.Contains(got, "OLLINONE_APP_URL=https://notes.example.com") {
		t.Fatalf("a missing variable is not added: %v", got)
	}
}
