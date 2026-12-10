package router

import (
	"encoding/json"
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
	var hubs []string
	if tunnelHub != "" {
		hubs = []string{tunnelHub}
	}
	return configWith(t, hubs, apps)
}

// configWith is config with every name the Tunnel serves the Hub at.
func configWith(t *testing.T, tunnelHubs []string, apps []AppRoute) map[string]any {
	t.Helper()
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa"}, HubUpstream: "hub:8080"})
	raw, err := json.Marshal(r.caddyConfig(tunnelHubs, apps))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out["apps"].(map[string]any)["http"].(map[string]any)["servers"].(map[string]any)
}

var notes = AppRoute{AppID: "org.example.notes", Host: "notes.hub.home.arpa", TunnelHost: "notes.example.com", Upstream: "notes-web:8080"}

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
// name under the new domain too, and every App only under the old one.
func TestWhileADomainChangeIsVerifiedTheHubIsServedAtBothNames(t *testing.T) {
	servers := configWith(t, []string{"hub.example.com", "hub.example.org"}, []AppRoute{notes})
	tunnel := servers["tunnel"].(map[string]any)
	if hosts := hostsOf(t, tunnel); !slices.Equal(hosts, []string{"hub.example.com", "hub.example.org", "notes.example.com"}) {
		t.Fatalf("tunnel server hosts = %v", hosts)
	}
	raw, _ := json.Marshal(tunnel)
	if n := strings.Count(string(raw), `"X-Ollinone-Door":["tunnel"]`); n != 2 {
		t.Fatalf("%d routes send the Hub requests through the tunnel, want 2: %s", n, raw)
	}
	evil := AppRoute{AppID: "org.example.evil", Host: "evil.hub.home.arpa", TunnelHost: "hub.example.org", Upstream: "evil:80"}
	servers = configWith(t, []string{"hub.example.com", "hub.example.org"}, []AppRoute{evil})
	if hosts := hostsOf(t, servers["tunnel"].(map[string]any)); !slices.Equal(hosts, []string{"hub.example.com", "hub.example.org"}) {
		t.Fatalf("an App takes the Hub's new name: tunnel server hosts = %v", hosts)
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
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa", "192.168.1.188"}, HubUpstream: "hub:8080"})
	raw, err := json.Marshal(r.caddyConfig([]string{"hub.example.com"}, []AppRoute{notes}))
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
