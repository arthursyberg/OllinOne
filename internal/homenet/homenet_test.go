package homenet_test

import (
	"net/http/httptest"
	"testing"

	"github.com/arthursyberg/OllinOne/internal/homenet"
)

func TestDefaultHomeNetworkIsPrivateAndLoopbackAddresses(t *testing.T) {
	p, err := homenet.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1":     true,
		"::1":           true,
		"10.1.2.3":      true,
		"172.20.0.5":    true,
		"192.168.1.20":  true,
		"fd12:3456::1":  true,
		"fe80::1":       true,
		"169.254.10.10": true,
		"8.8.8.8":       false,
		"100.64.0.1":    false,
		"172.32.0.1":    false,
		"2001:db8::1":   false,
		"not-an-ip":     false,
	} {
		if got := p.ContainsAddr(addr); got != want {
			t.Errorf("ContainsAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestHomeNetworkCanBeConfigured(t *testing.T) {
	p, err := homenet.Parse("192.168.50.0/24, 2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}
	if !p.ContainsAddr("192.168.50.7") || !p.ContainsAddr("2001:db8::9") {
		t.Error("configured networks not counted as home")
	}
	if p.ContainsAddr("10.0.0.1") {
		t.Error("10.0.0.1 counted as home although only 192.168.50.0/24 was configured")
	}
	if _, err := homenet.Parse("192.168.50.0/99"); err == nil {
		t.Error("invalid CIDR accepted")
	}
}

func TestClientAddressComesFromTrustedProxyOnly(t *testing.T) {
	p, _ := homenet.Parse("")
	trusted := homenet.StaticProxies("172.18.0.3")

	// Caddy (trusted) forwards a client from the internet.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.3:4444"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if p.FromHome(r, trusted) {
		t.Error("internet client forwarded by Caddy counted as home")
	}

	// Caddy forwards a home client.
	r.Header.Set("X-Forwarded-For", "192.168.1.20")
	if !p.FromHome(r, trusted) {
		t.Error("home client forwarded by Caddy not counted as home")
	}

	// A direct peer that is not a trusted proxy cannot claim an address.
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:5555"
	r.Header.Set("X-Forwarded-For", "192.168.1.20")
	if p.FromHome(r, trusted) {
		t.Error("untrusted peer spoofed a home address with X-Forwarded-For")
	}
}

func TestTunnelledRequestsAreNeverHome(t *testing.T) {
	p, _ := homenet.Parse("")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.3:4444"
	r.Header.Set("X-Forwarded-For", "172.18.0.9")
	r.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	if p.FromHome(r, homenet.StaticProxies("172.18.0.3")) {
		t.Error("request through Cloudflare Tunnel counted as home")
	}
}

func TestOnlyATrustedProxyIsBelievedAboutARequest(t *testing.T) {
	proxies := homenet.StaticProxies("172.18.0.5")
	for addr, want := range map[string]bool{"172.18.0.5:4711": true, "172.18.0.9:4711": false, "nonsense": false} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		if got := homenet.FromProxy(r, proxies); got != want {
			t.Errorf("FromProxy from %s = %v, want %v", addr, got, want)
		}
	}
}
