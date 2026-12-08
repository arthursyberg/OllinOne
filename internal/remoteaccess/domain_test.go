package remoteaccess

import (
	"errors"
	"testing"
)

func TestParseDomainTidiesWhatTheAdminTypes(t *testing.T) {
	for typed, want := range map[string]string{
		"example.com":               "example.com",
		" Example.COM ":             "example.com",
		"https://example.com/":      "example.com",
		"http://family.example.org": "family.example.org",
		"example.com.":              "example.com",
		"my-home.co.uk":             "my-home.co.uk",
	} {
		got, err := ParseDomain(typed)
		if err != nil || got != want {
			t.Fatalf("ParseDomain(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
}

func TestParseDomainRefusesWhatIsNotADomain(t *testing.T) {
	for _, typed := range []string{
		"", "com", "localhost", "192.168.1.10", "example.com:8443", "example.com/hub",
		"*.example.com", "-bad.example.com", "exa_mple.com", "hub.home.arpa",
		"nas.local", "box.internal", "user@example.com",
	} {
		if _, err := ParseDomain(typed); !errors.Is(err, ErrBadDomain) {
			t.Fatalf("ParseDomain(%q): err = %v, want ErrBadDomain", typed, err)
		}
	}
}

func TestAddressesUnderTheDomain(t *testing.T) {
	if got := HubHost("example.com"); got != "hub.example.com" {
		t.Fatalf("HubHost = %q", got)
	}
	if got := AppHost("example.com", "notes"); got != "notes.example.com" {
		t.Fatalf("AppHost = %q", got)
	}
}
