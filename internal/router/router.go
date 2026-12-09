// Package router keeps Caddy, the Hub's front door, in step with the Hub.
// Caddy is configured only through its admin API: the Router builds the
// whole config from Hub state and loads it atomically with POST /load.
package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/arthursyberg/OllinOne/internal/trust"
)

// Config is what the Router needs to know to build Caddy's config.
type Config struct {
	// CaddyAdmin is the path of the Unix socket Caddy's admin API listens
	// on. A socket rather than a port, because Caddy joins every App's
	// network and the admin API has no authentication: an App must never
	// reach it.
	CaddyAdmin string
	// HubHosts are the addresses the Hub is served at (names or IPs).
	HubHosts []string
	// HubUpstream is where Caddy reaches the Hub, e.g. hub:8080.
	HubUpstream string
	// CaddyPKIDir is where Caddy finds the root CA files.
	CaddyPKIDir string
	// RootCA is the root certificate in those files. It names the CA
	// inside Caddy, so a Hub restored onto a fresh Core, whose root
	// changed, never serves what Caddy issued under the fresh root.
	RootCA *x509.Certificate
}

// RemotePort is the port of Caddy's plain-HTTP server for Cloudflare
// Tunnel: cloudflared sends it every request that came in through the
// tunnel. Cloudflare has already ended HTTPS at its edge, and the hop from
// cloudflared to Caddy stays inside the Core.
const RemotePort = 8081

// AppRoute sends one App's addresses to its web container.
type AppRoute struct {
	// AppID is the App's id, used to name the route.
	AppID string
	// Host is the App's own address, such as notes.hub.home.arpa.
	Host string
	// RemoteHost is the App's address under the Admin's own domain, such
	// as notes.example.com, while remote access is on; empty otherwise.
	RemoteHost string
	// Upstream is where Caddy reaches the App's web container, host:port
	// on the App's network.
	Upstream string
}

// Router pushes the Hub's routing to Caddy.
type Router struct {
	cfg    Config
	client *http.Client
	mu     sync.Mutex
}

// New returns a Router for cfg.
func New(cfg Config) *Router {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &Router{cfg: cfg, client: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", cfg.CaddyAdmin)
			},
		},
	}}
}

// AdminListen is Caddy's admin address for the socket at socketPath, in
// Caddy's syntax. The socket is world-writable inside the volume only the
// Hub and Caddy mount, because they run as different users.
func AdminListen(socketPath string) string {
	return "unix/" + socketPath + "|0666"
}

// Sync loads the full config into Caddy with exactly the given App routes,
// retrying until Caddy's admin API accepts it or ctx ends. Loading an
// unchanged config is a no-op in Caddy. Calls are serialised, so the last
// call wins.
//
// remoteHub is the Hub's address under the Admin's own domain while
// remote access is on, and empty otherwise. When set, Caddy also serves
// the Hub and every App with a RemoteHost on RemotePort for cloudflared,
// and on its HTTPS port too, so that Apps' servers reach the Hub's issuer
// at its remote address without leaving the Core.
func (r *Router) Sync(ctx context.Context, remoteHub string, apps []AppRoute) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	body, err := json.Marshal(r.caddyConfig(remoteHub, apps))
	if err != nil {
		return err
	}
	var lastErr error
	for {
		lastErr = r.load(ctx, body)
		if lastErr == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("router: loading Caddy config: %w (last error: %v)", ctx.Err(), lastErr)
		case <-time.After(time.Second):
		}
	}
}

func (r *Router) load(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://caddy-admin/load", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("caddy /load: %s: %s", resp.Status, msg)
	}
	return nil
}

type obj = map[string]any

// caCaddyID names the Hub's CA inside Caddy's pki app: Caddy keeps the
// intermediate certificate it derives from the root, and every certificate
// it issues, under this name, so the name changes with the root.
func (r *Router) caCaddyID() string {
	if r.cfg.RootCA == nil {
		return "ollinone"
	}
	sum := sha256.Sum256(r.cfg.RootCA.Raw)
	return "ollinone-" + hex.EncodeToString(sum[:6])
}

func (r *Router) caddyConfig(remoteHub string, apps []AppRoute) obj {
	hubHosts := append([]string(nil), r.cfg.HubHosts...)
	if remoteHub != "" {
		hubHosts = append(hubHosts, remoteHub)
	}
	routes := []obj{proxyRoute("hub", obj{"host": hubHosts}, r.cfg.HubUpstream)}
	subjects := append([]string(nil), hubHosts...)
	var remoteRoutes []obj
	if remoteHub != "" {
		remoteRoutes = append(remoteRoutes, markRemote(), tunnelRoute("remote-hub", remoteHub, r.cfg.HubUpstream))
	}
	for _, a := range apps {
		id := "app-" + strings.ReplaceAll(a.AppID, ".", "-")
		hosts := []string{a.Host}
		if remoteHub != "" && a.RemoteHost != "" && a.RemoteHost != remoteHub {
			hosts = append(hosts, a.RemoteHost)
			remoteRoutes = append(remoteRoutes, tunnelRoute("remote-"+id, a.RemoteHost, a.Upstream))
		}
		routes = append(routes, proxyRoute(id, obj{"host": hosts}, a.Upstream))
		subjects = append(subjects, hosts...)
	}
	hub := obj{
		"listen": []string{":443"},
		"routes": routes,
		// The plain-HTTP server below makes its own redirects.
		"automatic_https": obj{"disable_redirects": true},
	}
	// Browsers send no server name (SNI) when opened at an IP address, and
	// Caddy, behind Docker's port mapping, then looks for a certificate for
	// its container address instead and fails the handshake. Without a
	// name, use the certificate of the Hub's IP address.
	if ip := firstIP(r.cfg.HubHosts); ip != "" {
		hub["tls_connection_policies"] = []obj{{"default_sni": ip}}
	}
	servers := obj{
		"hub": hub,
		"plain": obj{
			"listen": []string{":80"},
			"routes": r.plainRoutes(),
		},
	}
	if remoteHub != "" {
		servers["remote"] = obj{
			"listen":          []string{fmt.Sprintf(":%d", RemotePort)},
			"routes":          append(remoteRoutes, notFound()),
			"automatic_https": obj{"disable": true},
		}
	}
	caID := r.caCaddyID()
	return obj{
		"admin": obj{"listen": AdminListen(r.cfg.CaddyAdmin)},
		"apps": obj{
			"pki": obj{"certificate_authorities": obj{caID: obj{
				"name":          "OllinOne Hub CA",
				"install_trust": false,
				"root": obj{
					"certificate": path.Join(r.cfg.CaddyPKIDir, rootCertFile),
					"private_key": path.Join(r.cfg.CaddyPKIDir, rootKeyFile),
				},
			}}},
			// Every served host must be listed as a subject: Caddy's automatic
			// HTTPS gives non-public names (such as *.home.arpa) its own
			// "local" CA unless a policy names them explicitly. Leaf lifetime
			// stays below the 7-day intermediate Caddy derives from our root.
			"tls": obj{"automation": obj{"policies": []obj{{
				"subjects": subjects,
				"issuers":  []obj{{"module": "internal", "ca": caID, "lifetime": "72h"}},
			}}}},
			"http": obj{"servers": servers},
		},
	}
}

// plainRoutes serve plain HTTP. A device that does not trust the Hub yet
// gets the guide to trusting it, and the root certificate, without a
// certificate warning; every other request is sent to HTTPS.
func (r *Router) plainRoutes() []obj {
	guide := obj{"host": r.cfg.HubHosts, "path": []string{trust.GuidePath, trust.GuidePath + "/*"}}
	return []obj{proxyRoute("trust-guide", guide, r.cfg.HubUpstream), {
		"@id": "to-https",
		"handle": []obj{{
			"handler":     "static_response",
			"status_code": http.StatusPermanentRedirect,
			"headers":     obj{"Location": []string{"https://{http.request.host}{http.request.uri}"}},
		}},
	}}
}

// markRemote makes sure every request on the tunnel's server carries
// Cf-Connecting-Ip, which Cloudflare sets on every request through its
// tunnel and by which the Hub knows a request is not from the home
// network. A request that reached the server some other way (an App can
// reach Caddy on its network) counts as remote too, never as home.
func markRemote() obj {
	return obj{
		"@id":   "mark-remote",
		"match": []obj{{"not": []obj{{"header": obj{"Cf-Connecting-Ip": []string{"*"}}}}}},
		"handle": []obj{{
			"handler": "headers",
			"request": obj{"set": obj{"Cf-Connecting-Ip": []string{"{http.request.remote.host}"}}},
		}},
	}
}

// tunnelRoute sends requests for host that came through the tunnel to
// upstream, telling it the browser used HTTPS (Cloudflare's edge ended it),
// so Apps build https addresses.
func tunnelRoute(id, host, upstream string) obj {
	return proxyRoute(id, obj{"host": []string{host}}, upstream, obj{"X-Forwarded-Proto": []string{"https"}})
}

// notFound answers what no route matched.
func notFound() obj {
	return obj{"@id": "not-found", "handle": []obj{{"handler": "static_response", "status_code": http.StatusNotFound}}}
}

// proxyRoute sends requests that match to upstream, setting the request
// headers in setHeaders, if given, on the way.
func proxyRoute(id string, match obj, upstream string, setHeaders ...obj) obj {
	proxy := obj{
		"handler":   "reverse_proxy",
		"upstreams": []obj{{"dial": upstream}},
	}
	if len(setHeaders) > 0 {
		proxy["headers"] = obj{"request": obj{"set": setHeaders[0]}}
	}
	return obj{
		"@id":      id,
		"match":    []obj{match},
		"terminal": true,
		"handle":   []obj{proxy},
	}
}

// firstIP returns the first of hosts that is an IP address, or "".
func firstIP(hosts []string) string {
	for _, h := range hosts {
		if net.ParseIP(h) != nil {
			return h
		}
	}
	return ""
}
