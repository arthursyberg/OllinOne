package main

import "testing"

// A Core keeps the compose.yaml it was installed with when it updates, and
// older ones hand the Hub OLLINONE_HUB_UPSTREAM=hub:8080. An App may name an
// image "hub", so Caddy must not be sent to that bare name.
func TestTheHubsUpstreamNamesThePlatformNetworkWhateverAnOlderComposeFileSays(t *testing.T) {
	env := map[string]string{
		"OLLINONE_DATABASE_URL":     "postgres://hub@/hub",
		"OLLINONE_INSTANCE":         "ollinone",
		"OLLINONE_PLATFORM_NETWORK": "ollinone_hub",
		"OLLINONE_HUB_UPSTREAM":     "hub:8080",
	}
	c, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if want := "hub.ollinone_hub:8080"; c.HubUpstream != want {
		t.Fatalf("Caddy reaches the Hub at %q, want %q", c.HubUpstream, want)
	}
}
