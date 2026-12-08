package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/remoteaccess"
)

// Addresses with remote access. While it is on, every App is also served
// at <address>.<the Admin's domain>: its client may send Users back to
// both addresses, the App is told its remote address (OLLINONE_APP_URL)
// and the Hub's remote issuer (OLLINONE_OIDC_ISSUER), and on its network
// Caddy also answers to the Hub's remote name, so the App's server reaches
// the issuer without leaving the Core. Turning remote access on or off
// changes all of that for every installed App, with no reinstall: the
// App's containers are recreated with the new values and keep their App
// Data.

// SetRemote turns remote access on for Apps under domain, or off when
// domain is empty, and re-addresses every installed App. The issuer the
// Apps are handed is the Provider's at the time of the call, so change it
// first. A failure for one App does not stop the others; calling SetRemote
// again finishes the job.
func (l *Lifecycle) SetRemote(ctx context.Context, domain string) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.remote.Store(&domain)
	return l.readdress(ctx)
}

// RemoteDomain is the Admin's domain while remote access is on, else "".
func (l *Lifecycle) RemoteDomain() string {
	if d := l.remote.Load(); d != nil {
		return *d
	}
	return ""
}

// remoteHub is the Hub's remote address, or "" while remote access is off.
func (l *Lifecycle) remoteHub() string {
	if d := l.RemoteDomain(); d != "" {
		return remoteaccess.HubHost(d)
	}
	return ""
}

// address is an App's web.address, recovered from its home address.
func (l *Lifecycle) address(host string) string {
	return strings.TrimSuffix(host, "."+l.cfg.AppDomain)
}

// remoteHost is the App's remote address, or "" while remote access is off.
func (l *Lifecycle) remoteHost(host string) string {
	if d := l.RemoteDomain(); d != "" {
		return remoteaccess.AppHost(d, l.address(host))
	}
	return ""
}

// appURL is the address the App is told it is served at: its remote one
// while remote access is on, which works at home too.
func (l *Lifecycle) appURL(host string) string {
	if r := l.remoteHost(host); r != "" {
		return "https://" + r
	}
	return "https://" + host
}

// redirectURIs are the addresses the App's client may send Users back to:
// each path at the App's home address and, while remote access is on, at
// its remote address.
func (l *Lifecycle) redirectURIs(host string, paths []string) []string {
	hosts := []string{host}
	if r := l.remoteHost(host); r != "" {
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
// Hub's own name and, while remote access is on, its remote name.
func (l *Lifecycle) caddyAliases() []string {
	var out []string
	if l.cfg.HubName != "" && net.ParseIP(l.cfg.HubName) == nil {
		out = append(out, l.cfg.HubName)
	}
	if r := l.remoteHub(); r != "" {
		out = append(out, r)
	}
	return out
}

// readdress brings Caddy's routes and every installed App in line with
// whether remote access is on. It changes only what differs, so running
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
		"OLLINONE_APP_URL":     l.appURL(a.host),
		"OLLINONE_OIDC_ISSUER": l.clients.Issuer(),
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
