package apppackage_test

import (
	"reflect"
	"testing"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func TestSettingsTakeWhatTheAdminFilledInOrTheirDefaults(t *testing.T) {
	m, _ := apppackage.Check(fixture("valid"))
	got, problems := apppackage.ResolveSettings(m.Settings, map[string]any{
		"MAX_UPLOAD_MB":      12.5,
		"MAIL_PASSWORD":      "s3cret",
		"SITE_TITLE":         nil, // null keeps the default
		"ALLOW_PUBLIC_LINKS": "",  // so does an empty value
	})
	if len(problems) != 0 {
		t.Fatalf("problems:\n%s", apppackage.FormatProblems(problems))
	}
	want := []apppackage.SettingValue{
		{Key: "SITE_TITLE", Value: "Our notes"},
		{Key: "MAX_UPLOAD_MB", Value: "12.5"},
		{Key: "ALLOW_PUBLIC_LINKS", Value: "false"},
		{Key: "MAIL_PASSWORD", Value: "s3cret", Secret: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("settings = %+v\nwant %+v", got, want)
	}
}

func TestAnOptionalSettingWithoutValueOrDefaultIsLeftOut(t *testing.T) {
	declared := []apppackage.Setting{{Key: "TOKEN", Label: "Token", Type: "secret"}}
	got, problems := apppackage.ResolveSettings(declared, nil)
	if len(got) != 0 || len(problems) != 0 {
		t.Fatalf("got %+v, %v", got, problems)
	}
}

func TestSettingsRefuseWrongTypesUnknownKeysAndMissingRequiredValues(t *testing.T) {
	declared := []apppackage.Setting{
		{Key: "NAME", Label: "Name", Type: "string", Required: true},
		{Key: "LIMIT", Label: "Limit", Type: "number"},
		{Key: "OPEN", Label: "Open", Type: "boolean"},
	}
	_, problems := apppackage.ResolveSettings(declared, map[string]any{
		"NAME":  "",
		"LIMIT": "ten",
		"OPEN":  "yes",
		"OTHER": 1.0,
	})
	expectProblem(t, problems, "settings.NAME", "Name is required")
	expectProblem(t, problems, "settings.LIMIT", "Limit must be a number")
	expectProblem(t, problems, "settings.OPEN", "true or false")
	expectProblem(t, problems, "settings.OTHER", `no setting "OTHER"`)
}
