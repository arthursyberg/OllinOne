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
	"net/http"
	"path"
	"time"
)

// Config is what the Router needs to know to build Caddy's config.
type Config struct {
	// CaddyAdmin is the base URL of Caddy's admin API, e.g. http://caddy:2019.
	CaddyAdmin string
	// HubHosts are the addresses the Hub is served at (names or IPs).
	HubHosts []string
	// HubUpstream is where Caddy reaches the Hub, e.g. hub:8080.
	HubUpstream string
	// CaddyPKIDir is where Caddy finds the root CA files.
	CaddyPKIDir string
}

// Router pushes the Hub's routing to Caddy.
type Router struct {
	cfg    Config
	client *http.Client
}

// New returns a Router for cfg.
func New(cfg Config) *Router {
	return &Router{cfg: cfg, client: &http.Client{Timeout: 30 * time.Second}}
}

// Sync loads the full config into Caddy, retrying until Caddy's admin API
// accepts it or ctx ends. Loading an unchanged config is a no-op in Caddy.
func (r *Router) Sync(ctx context.Context) error {
	body, err := json.Marshal(r.caddyConfig())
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.cfg.CaddyAdmin+"/load", bytes.NewReader(body))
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

// caCaddyID names the Hub's CA inside Caddy's pki app.
const caCaddyID = "ollinone"

func (r *Router) caddyConfig() obj {
	hubRoute := obj{
		"@id":      "hub",
		"match":    []obj{{"host": r.cfg.HubHosts}},
		"terminal": true,
		"handle": []obj{{
			"handler":   "reverse_proxy",
			"upstreams": []obj{{"dial": r.cfg.HubUpstream}},
		}},
	}
	return obj{
		"admin": obj{"listen": "0.0.0.0:2019"},
		"apps": obj{
			"pki": obj{"certificate_authorities": obj{caCaddyID: obj{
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
				"subjects": r.cfg.HubHosts,
				"issuers":  []obj{{"module": "internal", "ca": caCaddyID, "lifetime": "72h"}},
			}}}},
			"http": obj{"servers": obj{"hub": obj{
				"listen": []string{":443"},
				"routes": []obj{hubRoute},
			}}},
		},
	}
}
