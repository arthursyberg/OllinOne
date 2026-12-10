package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/tunnel"
)

// Addresses under the Tunnel's domain. Once first-run setup has the
// domain, every App is served at <address>.<domain> through the Tunnel as
// well as at its home address inside the Core: its client may send Users
// back to both addresses, and the App is told its address under the domain
// (OLLINONE_APP_URL) and the Hub's issuer (OLLINONE_OIDC_ISSUER). Its
// server keeps discovering the issuer inside the Core, at the Hub's own
// name (OLLINONE_OIDC_DISCOVERY_URL). Setting the domain changes
// all of that for every installed App, with no reinstall: the App's
// containers are recreated with the new values and keep their App Data.

// SetTunnelDomain gives Apps addresses under the Tunnel's domain and
// re-addresses every installed App. The issuer the Apps are handed is the
// Provider's at the time of the call, so change it first. A failure for
// one App does not stop the others; calling SetTunnelDomain again finishes
// the job.
func (l *Lifecycle) SetTunnelDomain(ctx context.Context, domain string) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.domain.Store(&domain)
	l.verifying = ""
	return l.readdress(ctx)
}

// VerifyTunnelDomain serves the Hub at its address under domain through
// the Tunnel too, beside its address now, while a change of the Tunnel's
// domain to domain is verified: a browser must reach the Hub there before
// anything moves. Apps keep their addresses. "" stops serving it there.
func (l *Lifecycle) VerifyTunnelDomain(ctx context.Context, domain string) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.verifying = domain
	return l.syncRoutes(ctx, "")
}

// TunnelDomain is the Tunnel's domain, or "" before setup has it.
func (l *Lifecycle) TunnelDomain() string {
	if d := l.domain.Load(); d != nil {
		return *d
	}
	return ""
}

// tunnelHubs are the Hub's addresses through the Tunnel: under the
// Tunnel's domain, then under the domain a change is being verified for.
// None before setup has a domain. The caller holds l.mu.
func (l *Lifecycle) tunnelHubs() []string {
	d := l.TunnelDomain()
	if d == "" {
		return nil
	}
	hubs := []string{tunnel.HubHost(d)}
	if l.verifying != "" && l.verifying != d {
		hubs = append(hubs, tunnel.HubHost(l.verifying))
	}
	return hubs
}

// address is an App's web.address, recovered from its home address.
func (l *Lifecycle) address(host string) string {
	return strings.TrimSuffix(host, "."+l.cfg.AppDomain)
}

// tunnelHost is the App's address under the Tunnel's domain, or "".
func (l *Lifecycle) tunnelHost(host string) string {
	if d := l.TunnelDomain(); d != "" {
		return tunnel.AppHost(d, l.address(host))
	}
	return ""
}

// appURL is the address the App is served at: under the Tunnel's domain,
// the way every browser reaches it (its home address only before setup
// has a domain, when no App can be installed yet).
func (l *Lifecycle) appURL(host string) string {
	if r := l.tunnelHost(host); r != "" {
		return "https://" + r
	}
	return "https://" + host
}

// redirectURIs are the addresses the App's client may send Users back to:
// each path at the App's home address and at its address under the
// Tunnel's domain.
func (l *Lifecycle) redirectURIs(host string, paths []string) []string {
	hosts := []string{host}
	if r := l.tunnelHost(host); r != "" {
		hosts = append(hosts, r)
	}
	var out []string
	for _, h := range hosts {
		for _, p := range paths {
			out = append(out, "https://"+h+p)
		}
	}
	return out
}

// caddyAliases are the names Caddy answers to on every App's network: the
// Hub's own name, at which the App's server reaches the issuer inside the
// Core. The Hub's name under the Tunnel's domain is not one of them: an
// App that calls it goes through the Tunnel like a browser.
func (l *Lifecycle) caddyAliases() []string {
	if l.cfg.HubName != "" && net.ParseIP(l.cfg.HubName) == nil {
		return []string{l.cfg.HubName}
	}
	return nil
}

// readdress brings Caddy's routes and every installed App in line with
// the Tunnel's domain. It changes only what differs, so running
// it again, or at every start, is cheap. The caller holds l.mu.
func (l *Lifecycle) readdress(ctx context.Context) error {
	if err := l.syncRoutes(ctx, ""); err != nil {
		return err
	}
	apps, err := l.installedApps(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range apps {
		if err := l.readdressApp(ctx, a); err != nil {
			errs = append(errs, fmt.Errorf("lifecycle: re-addressing %s: %w", a.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (l *Lifecycle) readdressApp(ctx context.Context, a installedApp) error {
	current, err := l.clients.RedirectURIs(ctx, a.ID)
	if err != nil {
		return err
	}
	// The App's redirect paths are those registered at its home address.
	var paths []string
	for _, r := range current {
		if u, err := url.Parse(r); err == nil && u.Host == a.host {
			paths = append(paths, u.RequestURI())
		}
	}
	if want := l.redirectURIs(a.host, paths); len(paths) > 0 && !equalStrings(current, want) {
		if err := l.clients.SetRedirectURIs(ctx, a.ID, want); err != nil {
			return err
		}
	}
	recreated, err := l.docker.readdressApp(ctx, a.ID, l.caddyAliases(), map[string]string{
		"OLLINONE_APP_URL":            l.appURL(a.host),
		"OLLINONE_OIDC_ISSUER":        l.clients.Issuer(),
		"OLLINONE_OIDC_DISCOVERY_URL": l.clients.InternalDiscoveryURL(),
	})
	if err != nil || !recreated || a.stopped || a.healthCheck == "" {
		return err
	}
	// Answer once the App is back, as an install does.
	return l.waitBack(ctx, a)
}

// waitBack waits until a recreated App passes its health check again.
func (l *Lifecycle) waitBack(ctx context.Context, a installedApp) error {
	ctx, cancel := context.WithTimeout(ctx, l.cfg.StartTimeout)
	defer cancel()
	for {
		last := l.checkHealth(ctx, a.host, a.healthCheck)
		if last == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the App did not pass its health check %s again within %s (last: %s)", a.healthCheck, l.cfg.StartTimeout, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
