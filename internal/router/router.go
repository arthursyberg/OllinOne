// Package router keeps Caddy, the Hub's front door, in step with the Hub.
// Caddy is configured only through its admin API: the Router builds the
// whole config from Hub state and loads it atomically with POST /load.
package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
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
	// HubUpstream is where Caddy reaches the Hub (see Upstream).
	HubUpstream string
}

// Upstream is the address at which Caddy dials port of container, a
// container's name or alias, on the Docker network named network.
//
// Caddy is on every App's network, and Docker looks a bare name up on all of
// them. An App picks its containers' names on its own network, so it could
// answer to a bare name meant for the Hub or another App. Docker looks
// <container>.<network> up on that network alone, and no App can take the
// whole as a name of its own: an image's name holds no dot.
func Upstream(container, network, port string) string {
	return net.JoinHostPort(container+"."+network, port)
}

// TunnelPort is the port of Caddy's plain-HTTP server for the Tunnel:
// cloudflared sends it every request that came in through the Tunnel.
// Cloudflare has already ended HTTPS at its edge, and the hop from
// cloudflared to Caddy stays inside the Core.
const TunnelPort = 8081

// InternalPort is the port of Caddy's plain-HTTP server inside the Core,
// which no Core publishes: the Hub reaches Apps through it (health checks,
// Notices), and Apps' servers reach the Hub's issuer. It serves the Hub's
// own names and every App's home address, over Docker networks that never
// leave the machine (ADR 0012).
const InternalPort = 8082

// InternalURL is the Hub's address inside the Core, at its own name
// hubName, which names Caddy on every App's network.
func InternalURL(hubName string) string {
	return fmt.Sprintf("http://%s:%d", hubName, InternalPort)
}

// DoorHeader names the door a request reached the Hub by. Caddy sets it on
// every request it sends the Hub, replacing any a client sent:
//
//   - DoorCore: the Core's own address over plain HTTP, where first-run
//     setup starts;
//   - DoorTunnel: the Tunnel, the way every browser reaches the Hub;
//   - DoorInternal: Caddy's server inside the Core (InternalPort), which
//     only the Core itself and Apps' servers reach.
const DoorHeader = "X-Ollinone-Door"

// The doors a request can reach the Hub by (see DoorHeader).
const (
	DoorCore     = "core"
	DoorTunnel   = "tunnel"
	DoorInternal = "internal"
)

// AppRoute sends one App's addresses to its web container.
type AppRoute struct {
	// AppID is the App's id, used to name the route.
	AppID string
	// Host is the App's own address, such as notes.hub.home.arpa.
	Host string
	// TunnelHost is the App's address under the Admin's own domain, such
	// as notes.example.com, once the Tunnel's domain is set; empty before.
	TunnelHost string
	// Upstream is where Caddy reaches the App's web container, on the
	// App's network (see Upstream).
	Upstream string
}

// Router pushes the Hub's routing to Caddy.
type Router struct {
	cfg    Config
	client *http.Client
	mu     sync.Mutex
	// What the last Sync loaded, which SetTrialHub loads again with its
	// trial host; synced says a Sync has loaded it.
	synced    bool
	tunnelHub string
	apps      []AppRoute
	// trialHub is another address the Hub is served at through the
	// Tunnel, while a change of the Tunnel's domain is being proven.
	trialHub string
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
// tunnelHub is the Hub's address under the Admin's own domain once the
// Tunnel's domain is set, and empty before. When set, Caddy serves the Hub
// and every App with a TunnelHost on TunnelPort for cloudflared.
func (r *Router) Sync(ctx context.Context, tunnelHub string, apps []AppRoute) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.synced, r.tunnelHub, r.apps = true, tunnelHub, apps
	return r.loadRetrying(ctx)
}

// SetTrialHub serves the Hub at host through the Tunnel as well, and ""
// stops: while a change of the Tunnel's domain waits for a browser to
// reach the Hub at its new address. It keeps every other route of the
// last Sync; before any Sync it only takes effect with the first.
func (r *Router) SetTrialHub(ctx context.Context, host string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.trialHub = host
	if !r.synced {
		return nil
	}
	return r.loadRetrying(ctx)
}

// loadRetrying loads the config of the last Sync, retrying until Caddy's
// admin API accepts it or ctx ends. r.mu is held.
func (r *Router) loadRetrying(ctx context.Context) error {
	body, err := json.Marshal(r.caddyConfig(r.tunnelHub, r.apps))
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

func (r *Router) caddyConfig(tunnelHub string, apps []AppRoute) obj {
	routes := []obj{hubRoute("hub", obj{"host": r.cfg.HubHosts}, r.cfg.HubUpstream, DoorInternal)}
	tunnelRoutes := []obj{markTunnel()}
	if tunnelHub != "" {
		tunnelRoutes = append(tunnelRoutes, hubRoute("tunnel-hub", obj{"host": []string{tunnelHub}}, r.cfg.HubUpstream, DoorTunnel))
	}
	if r.trialHub != "" && r.trialHub != tunnelHub {
		tunnelRoutes = append(tunnelRoutes, hubRoute("tunnel-trial-hub", obj{"host": []string{r.trialHub}}, r.cfg.HubUpstream, DoorTunnel))
	}
	for _, a := range apps {
		// The exact App id: Caddy refuses the whole config if two routes
		// share an @id.
		id := "app-" + a.AppID
		if tunnelHub != "" && a.TunnelHost != "" && a.TunnelHost != tunnelHub {
			tunnelRoutes = append(tunnelRoutes, tunnelRoute("tunnel-"+id, a.TunnelHost, a.Upstream))
		}
		routes = append(routes, proxyRoute(id, obj{"host": []string{a.Host}}, a.Upstream))
	}
	// Caddy ends HTTPS nowhere: Cloudflare's edge ends it for every
	// browser, and inside the Core everything is plain HTTP.
	noAutoHTTPS := obj{"disable": true}
	servers := obj{
		"internal": obj{
			"listen":          []string{fmt.Sprintf(":%d", InternalPort)},
			"routes":          append(routes, notFound("internal")),
			"automatic_https": noAutoHTTPS,
		},
		"plain": obj{
			"listen":          []string{":80"},
			"routes":          []obj{hubRoute("core", nil, r.cfg.HubUpstream, DoorCore)},
			"automatic_https": noAutoHTTPS,
		},
		// Always listening, so cloudflared reaches Caddy as soon as it
		// runs; it serves nothing until the Tunnel's domain is set.
		"tunnel": obj{
			"listen":          []string{fmt.Sprintf(":%d", TunnelPort)},
			"routes":          append(tunnelRoutes, notFound("tunnel")),
			"automatic_https": noAutoHTTPS,
		},
	}
	return obj{
		"admin": obj{"listen": AdminListen(r.cfg.CaddyAdmin)},
		"apps":  obj{"http": obj{"servers": servers}},
	}
}

// markTunnel makes sure every request on the tunnel's server carries
// Cf-Connecting-Ip, which Cloudflare sets on every request through its
// tunnel and by which the Hub knows a request is not from the home
// network. A request that reached the server some other way (an App can
// reach Caddy on its network) counts as coming from away too, never home.
func markTunnel() obj {
	return obj{
		"@id":   "mark-tunnel",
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

// hubRoute sends requests that match (all, if match is nil) to the Hub,
// telling it the door they came in by. Through the Tunnel the browser used
// HTTPS, as for tunnelRoute.
func hubRoute(id string, match obj, upstream, door string) obj {
	set := obj{DoorHeader: []string{door}}
	if door == DoorTunnel {
		set["X-Forwarded-Proto"] = []string{"https"}
	}
	return proxyRoute(id, match, upstream, set)
}

// notFound answers what no route of server matched. Caddy wants every
// route's @id unique across servers.
func notFound(server string) obj {
	return obj{"@id": server + "-not-found", "handle": []obj{{"handler": "static_response", "status_code": http.StatusNotFound}}}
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
	route := obj{
		"@id":      id,
		"terminal": true,
		"handle":   []obj{proxy},
	}
	if match != nil {
		route["match"] = []obj{match}
	}
	return route
}
