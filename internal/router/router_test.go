package router

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func hostsOf(t *testing.T, server map[string]any) []string {
	t.Helper()
	var hosts []string
	for _, r := range server["routes"].([]any) {
		for _, m := range asList(r.(map[string]any)["match"]) {
			for _, h := range asList(m.(map[string]any)["host"]) {
				hosts = append(hosts, h.(string))
			}
		}
	}
	return hosts
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// config builds Caddy's config and reads it back as JSON, as Caddy would.
func config(t *testing.T, tunnelHub string, apps []AppRoute) map[string]any {
	t.Helper()
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa"}, HubUpstream: Upstream("hub", "ollinone_hub", "8080")})
	raw, err := json.Marshal(r.caddyConfig(tunnelHub, apps))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out["apps"].(map[string]any)["http"].(map[string]any)["servers"].(map[string]any)
}

var notes = AppRoute{AppID: "org.example.notes", Host: "notes.hub.home.arpa", TunnelHost: "notes.example.com", Upstream: "notes-web.notes:8080"}

func TestBeforeTheDomainIsSetTheTunnelServesNothing(t *testing.T) {
	servers := config(t, "", []AppRoute{notes})
	tunnel, ok := servers["tunnel"].(map[string]any)
	if !ok {
		t.Fatal("no server for the tunnel")
	}
	if hosts := hostsOf(t, tunnel); len(hosts) != 0 {
		t.Fatalf("the tunnel serves %v before a domain is set", hosts)
	}
	if hosts := hostsOf(t, servers["internal"].(map[string]any)); slices.Contains(hosts, "notes.example.com") {
		t.Fatalf("a tunnel address served before a domain is set: %v", hosts)
	}
}

func TestTheTunnelServesTheHubAndAppsUnderTheDomain(t *testing.T) {
	servers := config(t, "hub.example.com", []AppRoute{notes})
	tunnel := servers["tunnel"].(map[string]any)
	if got := tunnel["listen"].([]any)[0]; got != ":8081" {
		t.Fatalf("tunnel server listens on %v", got)
	}
	if hosts := hostsOf(t, tunnel); !slices.Equal(hosts, []string{"hub.example.com", "notes.example.com"}) {
		t.Fatalf("tunnel server hosts = %v", hosts)
	}
	raw, _ := json.Marshal(tunnel)
	for _, want := range []string{`"Cf-Connecting-Ip"`, `"X-Forwarded-Proto":["https"]`, `"disable":true`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("tunnel server config lacks %s: %s", want, raw)
		}
	}
}

// Every request Caddy sends the Hub says which door it came in by, so the
// Hub can tell the Core's own address from the tunnel. Caddy sets the
// header itself, replacing any a client sent.
func TestEveryDoorTellsTheHubItsName(t *testing.T) {
	servers := config(t, "hub.example.com", nil)
	for server, door := range map[string]string{"plain": "core", "tunnel": "tunnel", "internal": "internal"} {
		raw, _ := json.Marshal(servers[server])
		if !strings.Contains(string(raw), `"X-Ollinone-Door":["`+door+`"]`) {
			t.Fatalf("the %s server does not mark requests to the Hub as door %q: %s", server, door, raw)
		}
	}
}

// The Core's own address sends the Hub everything:
// the Hub decides what it serves there (first-run setup only).
func TestTheCoreAddressReachesTheHub(t *testing.T) {
	plain := config(t, "", nil)["plain"].(map[string]any)
	raw, _ := json.Marshal(plain)
	if strings.Contains(string(raw), "static_response") {
		t.Fatalf("Caddy answers the Core's address itself: %s", raw)
	}
	routes := plain["routes"].([]any)
	last := routes[len(routes)-1].(map[string]any)
	if _, matches := last["match"]; matches {
		t.Fatalf("the last route of the Core's address does not catch everything: %v", last)
	}
}

// While a change of domain is verified, the Tunnel serves the Hub at its
// name under the new domain too, ahead of any App, and Apps stay put.
func TestWhileADomainChangeIsVerifiedTheHubIsServedAtBothNames(t *testing.T) {
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa"}, HubUpstream: Upstream("hub", "ollinone_hub", "8080")})
	if err := r.SetTrialHub(t.Context(), "hub.example.org"); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r.caddyConfig("hub.example.com", []AppRoute{notes}))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Apps struct {
			HTTP struct{ Servers map[string]map[string]any }
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if hosts := hostsOf(t, out.Apps.HTTP.Servers["tunnel"]); !slices.Equal(hosts, []string{"hub.example.com", "hub.example.org", "notes.example.com"}) {
		t.Fatalf("tunnel server hosts = %v", hosts)
	}
}

func TestAnAppCannotTakeTheHubsTunnelAddress(t *testing.T) {
	hub := AppRoute{AppID: "org.example.evil", Host: "hub.hub.home.arpa", TunnelHost: "hub.example.com", Upstream: "evil:80"}
	servers := config(t, "hub.example.com", []AppRoute{hub})
	if hosts := hostsOf(t, servers["tunnel"].(map[string]any)); !slices.Equal(hosts, []string{"hub.example.com"}) {
		t.Fatalf("tunnel server hosts = %v", hosts)
	}
}

// Inside the Core, Apps' servers and the Hub itself reach the Hub and
// every App at their home addresses over plain HTTP, on a port no Core
// publishes. Caddy ends HTTPS nowhere and holds no certificate authority.
func TestInsideTheCoreEverythingIsPlainHTTP(t *testing.T) {
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa", "192.168.1.188"}, HubUpstream: Upstream("hub", "ollinone_hub", "8080")})
	raw, err := json.Marshal(r.caddyConfig("hub.example.com", []AppRoute{notes}))
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{`"pki"`, `"tls"`, `"tls_connection_policies"`, `":443"`, `"certificate"`} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("Caddy's config still holds %s: %s", gone, raw)
		}
	}
	servers := config(t, "hub.example.com", []AppRoute{notes})
	internal := servers["internal"].(map[string]any)
	if got := internal["listen"].([]any)[0]; got != ":8082" {
		t.Fatalf("internal server listens on %v", got)
	}
	if hosts := hostsOf(t, internal); !slices.Equal(hosts, []string{"hub.home.arpa", "notes.hub.home.arpa"}) {
		t.Fatalf("internal server hosts = %v", hosts)
	}
	for name, s := range servers {
		if ah, _ := s.(map[string]any)["automatic_https"].(map[string]any); ah["disable"] != true {
			t.Fatalf("the %s server may turn on automatic HTTPS: %v", name, s)
		}
	}
	if got := InternalURL("hub.home.arpa"); got != "http://hub.home.arpa:8082" {
		t.Fatalf("InternalURL = %s", got)
	}
}

// Caddy refuses a config in which two routes share an @id.
func TestEveryRouteHasItsOwnID(t *testing.T) {
	seen := map[string]string{}
	for name, s := range config(t, "hub.example.com", []AppRoute{notes}) {
		for _, r := range s.(map[string]any)["routes"].([]any) {
			id, _ := r.(map[string]any)["@id"].(string)
			if id == "" {
				continue
			}
			if other, dup := seen[id]; dup {
				t.Fatalf("route @id %q is used by the %s and %s servers", id, other, name)
			}
			seen[id] = name
		}
	}
}

// Caddy refuses a config in which two routes share an @id, which would
// take every App's route down with theirs.
func TestAppsWhoseIDsDifferOnlyInPunctuationGetTheirOwnRouteIDs(t *testing.T) {
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa"}, HubUpstream: Upstream("hub", "ollinone_hub", "8080")})
	raw, err := json.Marshal(r.caddyConfig("hub.example.com", []AppRoute{
		{AppID: "org.a-b", Host: "one.hub.home.arpa", TunnelHost: "one.example.com", Upstream: "one:80"},
		{AppID: "org.a.b", Host: "two.hub.home.arpa", TunnelHost: "two.example.com", Upstream: "two:80"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`"@id":"([^"]*)"`).FindAllStringSubmatch(string(raw), -1) {
		if seen[m[1]] {
			t.Errorf("two routes have the @id %s", m[1])
		}
		seen[m[1]] = true
	}
}
