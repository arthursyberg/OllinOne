// Package homenet decides whether a request comes from the home network.
//
// The home network is a set of address ranges, by default every loopback,
// private (RFC 1918 and IPv6 unique local) and link-local address; the
// OLLINONE_HOME_NETWORKS setting replaces the default with chosen CIDRs.
// Carrier-grade NAT (100.64.0.0/10) is not home by default because VPN
// overlays and ISPs share it.
//
// The Hub sits behind Caddy, so the client's address is read from
// X-Forwarded-For only when the direct peer is a trusted proxy; Caddy
// replaces any X-Forwarded-For a client sends. A request that came through
// Cloudflare Tunnel (it carries Cf-Connecting-Ip) is never home, whatever
// address it arrives from.
package homenet

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// DefaultNetworks are the home network when none is configured.
var DefaultNetworks = []string{
	"127.0.0.0/8", "::1/128", // loopback
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", // RFC 1918
	"fc00::/7",                    // IPv6 unique local
	"169.254.0.0/16", "fe80::/10", // link-local
}

// Policy is a home network definition.
type Policy struct {
	prefixes []netip.Prefix
}

// Parse reads a comma-separated list of CIDRs. An empty list means
// DefaultNetworks.
func Parse(list string) (*Policy, error) {
	var cidrs []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.TrimSpace(c); c != "" {
			cidrs = append(cidrs, c)
		}
	}
	if len(cidrs) == 0 {
		cidrs = DefaultNetworks
	}
	p := &Policy{}
	for _, c := range cidrs {
		prefix, err := netip.ParsePrefix(c)
		if err != nil {
			return nil, fmt.Errorf("homenet: %q is not a CIDR: %w", c, err)
		}
		p.prefixes = append(p.prefixes, prefix.Masked())
	}
	return p, nil
}

// ContainsAddr reports whether addr (an IP address) is on the home network.
func (p *Policy) ContainsAddr(addr string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, prefix := range p.prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// FromHome reports whether r comes from the home network.
func (p *Policy) FromHome(r *http.Request, proxies Proxies) bool {
	if r.Header.Get("Cf-Connecting-Ip") != "" {
		return false
	}
	return p.ContainsAddr(ClientAddr(r, proxies))
}

// ClientAddr is the address of the client that sent r: the last
// X-Forwarded-For entry when the direct peer is a trusted proxy, otherwise
// the direct peer.
func ClientAddr(r *http.Request, proxies Proxies) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(peer)
	if err != nil {
		return ""
	}
	if proxies == nil || !proxies.Trusts(ip.Unmap()) {
		return peer
	}
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 {
		return peer
	}
	entries := strings.Split(xff[len(xff)-1], ",")
	return strings.TrimSpace(entries[len(entries)-1])
}

// FromProxy reports whether the direct peer that sent r is a trusted
// proxy, whose headers about the request the Hub may believe.
func FromProxy(r *http.Request, proxies Proxies) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(peer)
	return err == nil && proxies != nil && proxies.Trusts(ip.Unmap())
}

// Proxies decides which direct peers may tell the Hub the client's address.
type Proxies interface {
	Trusts(ip netip.Addr) bool
}

// StaticProxies trusts the given IP addresses.
func StaticProxies(ips ...string) Proxies {
	s := staticProxies{}
	for _, raw := range ips {
		if ip, err := netip.ParseAddr(raw); err == nil {
			s[ip.Unmap()] = true
		}
	}
	return s
}

type staticProxies map[netip.Addr]bool

func (s staticProxies) Trusts(ip netip.Addr) bool { return s[ip] }

// ResolvingProxies trusts the addresses that hosts (names or IPs) resolve
// to, re-resolving at most every ttl. On a Docker network this follows
// Caddy's container across restarts.
func ResolvingProxies(hosts []string, ttl time.Duration) Proxies {
	return &resolvingProxies{hosts: hosts, ttl: ttl}
}

type resolvingProxies struct {
	hosts []string
	ttl   time.Duration

	mu       sync.Mutex
	ips      staticProxies
	resolved time.Time
}

func (p *resolvingProxies) Trusts(ip netip.Addr) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	age := time.Since(p.resolved)
	if p.ips == nil || age > p.ttl || (!p.ips[ip] && age > time.Second) {
		// Re-resolve when stale, and also on a miss (at most once a
		// second) so a restarted Caddy with a new address is trusted.
		p.resolve()
	}
	return p.ips[ip]
}

func (p *resolvingProxies) resolve() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips := staticProxies{}
	for _, h := range p.hosts {
		if ip, err := netip.ParseAddr(h); err == nil {
			ips[ip.Unmap()] = true
			continue
		}
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ips[a.Unmap()] = true
		}
	}
	p.ips = ips
	p.resolved = time.Now()
}
