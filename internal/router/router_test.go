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
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"hub.home.arpa"}, HubUpstream: "hub:8080", CaddyPKIDir: "/pki"})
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
	if hosts := hostsOf(t, servers["hub"].(map[string]any)); slices.Contains(hosts, "notes.example.com") {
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
	// The same names are served over HTTPS inside the Core, so Apps reach
	// the issuer at its address under the domain.
	hosts := hostsOf(t, servers["hub"].(map[string]any))
	for _, want := range []string{"hub.home.arpa", "hub.example.com", "notes.hub.home.arpa", "notes.example.com"} {
		if !slices.Contains(hosts, want) {
			t.Fatalf("HTTPS server hosts %v lack %s", hosts, want)
		}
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
	for server, door := range map[string]string{"plain": "core", "tunnel": "tunnel", "hub": "https"} {
		raw, _ := json.Marshal(servers[server])
		if !strings.Contains(string(raw), `"X-Ollinone-Door":["`+door+`"]`) {
			t.Fatalf("the %s server does not mark requests to the Hub as door %q: %s", server, door, raw)
		}
	}
}

// The Core's own address sends the Hub everything but the trust guide:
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

func TestAnAppCannotTakeTheHubsTunnelAddress(t *testing.T) {
	hub := AppRoute{AppID: "org.example.evil", Host: "hub.hub.home.arpa", TunnelHost: "hub.example.com", Upstream: "evil:80"}
	servers := config(t, "hub.example.com", []AppRoute{hub})
	if hosts := hostsOf(t, servers["tunnel"].(map[string]any)); !slices.Equal(hosts, []string{"hub.example.com"}) {
		t.Fatalf("tunnel server hosts = %v", hosts)
	}
}

func TestAHubAtAnIPAddressServesItsCertificateWithoutSNI(t *testing.T) {
	r := New(Config{CaddyAdmin: "/run/caddy.sock", HubHosts: []string{"ollinone.local", "192.168.1.188"}, HubUpstream: "hub:8080", CaddyPKIDir: "/pki"})
	raw, _ := json.Marshal(r.caddyConfig("", nil))
	if !strings.Contains(string(raw), `"tls_connection_policies":[{"default_sni":"192.168.1.188"}]`) {
		t.Fatalf("no default SNI for the Hub's IP address: %s", raw)
	}
	if _, ok := config(t, "", nil)["hub"].(map[string]any)["tls_connection_policies"]; ok {
		t.Fatal("a Hub with no IP address got a default SNI")
	}
}
