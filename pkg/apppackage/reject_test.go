package apppackage_test

import (
	"testing"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func TestCheckRejects(t *testing.T) {
	cases := []struct {
		fixture string
		field   string
		want    string
	}{
		{"unknown-field", "", "field ports not found"},
		{"missing-fields", "id", "required"},
		{"missing-fields", "version", "semantic version"},
		{"missing-fields", "dataVersion", "whole number"},
		{"data-version-fraction", "", `dataVersion "2.5" is not a whole number`},
		{"license-not-osi", "license", "not an OSI-approved"},
		{"privileged", "images[0].privileged", "privileged containers are not allowed"},
		{"host-network", "images[0].network", "host networking is not allowed"},
		{"host-mount", "images[0].mounts[1].hostPath", "host mounts are not allowed"},
		{"unsupported-engine", "needs.databases[0].engine", `"mysql" is not supported`},
		{"unpinned-image", "images[0].image", "pinned by digest"},
		{"missing-fields", "web.address", "required"},
		{"bad-address", "web.address", "lower-case letters, digits and hyphens"},
		{"hub-address", "web.address", "kept for the Hub itself"},
		{"reserved-setting", "settings[0].key", "must not start with OLLINONE_"},
		{"duplicate-secret", "needs.secrets[1].name", "declared twice"},
		{"bad-sister-app-id", "sisterApp.id", "not a lowercase reverse-domain identifier"},
	}
	for _, tc := range cases {
		t.Run(tc.fixture+"/"+tc.field, func(t *testing.T) {
			_, problems := apppackage.Check(fixture(tc.fixture))
			expectProblem(t, problems, tc.field, tc.want)
		})
	}
}
