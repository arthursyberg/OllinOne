package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
)

// Changing the Tunnel's token or domain from settings (see tunnel.Change).
// Every App restarts and every User signs in again after a new domain, so
// the front end says so before the Admin asks.
//
//	POST   /tunnel/change         (Admin) {"token": "<new tunnel token or install command, or empty>",
//	                              "domain": "<new domain, or empty>"}: 202 with the change, the
//	                              routes to add, and the link a browser must follow, at
//	                              https://hub.<domain>/tunnel-change?token=<one-time token>
//	GET    /tunnel/change         (Admin) the change under way, or the last one
//	DELETE /tunnel/change         (Admin) calls off the change under way
//	POST   /tunnel/change/verify  (through the Tunnel, at the changed Hub's address)
//	                              {"token": "..."}: verifies and saves the change
//
// Tunnel Repair makes the same kind of change from another door; see
// tunnel_repair.go. There is only ever one at a time.
func (s *server) routesTunnelChange(mux *http.ServeMux) {
	mux.HandleFunc("POST "+Prefix+"/tunnel/change", s.adminOnly(s.startTunnelChange))
	mux.HandleFunc("GET "+Prefix+"/tunnel/change", s.adminOnly(s.getTunnelChange))
	mux.HandleFunc("DELETE "+Prefix+"/tunnel/change", s.adminOnly(s.cancelTunnelChange))
	mux.HandleFunc("POST "+Prefix+"/tunnel/change/verify", s.verifyTunnelChange)
}

// tunnelChangePath is the front end's page the link of a change made in
// settings opens.
const tunnelChangePath = "/tunnel-change"

type tunnelChangeJSON struct {
	State    tunnel.ChangeState `json:"state"`
	Domain   string             `json:"domain"`
	TunnelID string             `json:"tunnelId"`
	HubURL   string             `json:"hubUrl"`
	// Routes are the routes the changed Tunnel needs in the Cloudflare
	// dashboard.
	Routes []routeJSON `json:"routes"`
	// Expires is when a verifying change is given up.
	Expires *time.Time `json:"expiresAt,omitempty"`
	// URL is the link a browser must follow; only in the answer that
	// starts the change.
	URL   string   `json:"url,omitempty"`
	Logs  []string `json:"logs,omitempty"`
	Error string   `json:"error,omitempty"`
}

func toTunnelChangeJSON(c tunnel.Change) tunnelChangeJSON {
	out := tunnelChangeJSON{State: c.State, Domain: c.Domain, TunnelID: c.TunnelID, HubURL: tunnel.HubURL(c.Domain),
		Routes: tunnelRoutes(c.Domain), Logs: c.Logs, Error: c.Error}
	if c.State == tunnel.ChangeVerifying {
		out.Expires = &c.Expires
	}
	return out
}

// withLink is c with the link that carries its one-time token to the front
// end's page, at the Hub's address under the changed Tunnel.
func (c tunnelChangeJSON) withLink(page, token string) tunnelChangeJSON {
	c.URL = c.HubURL + page + "?token=" + token
	return c
}

func (s *server) startTunnelChange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Domain string `json:"domain"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, link, err := s.Tunnel.StartChange(r.Context(), in.Token, in.Domain)
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toTunnelChangeJSON(c).withLink(tunnelChangePath, link))
}

func (s *server) getTunnelChange(w http.ResponseWriter, r *http.Request) {
	c, err := s.Tunnel.CurrentChange()
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelChangeJSON(c))
}

func (s *server) cancelTunnelChange(w http.ResponseWriter, r *http.Request) {
	c, err := s.Tunnel.CancelChange()
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelChangeJSON(c))
}

// verifyTunnelChange finishes a change, made in settings or in Tunnel
// Repair, whose link a browser followed. The link's one-time token is what
// allows it: a browser at a new domain has no session there yet.
func (s *server) verifyTunnelChange(w http.ResponseWriter, r *http.Request) {
	if s.door(r) != router.DoorTunnel {
		writeError(w, http.StatusForbidden, "not_through_tunnel", "this link only works at the Hub's address, through the Tunnel")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	st, err := s.Tunnel.FinishChange(r.Context(), in.Token, r.Host)
	out := struct {
		tunnelJSON
		// Warning says what is left undone of a change that is saved.
		Warning string `json:"warning,omitempty"`
	}{tunnelJSON: toTunnelJSON(st)}
	if errors.Is(err, tunnel.ErrNotAllMoved) {
		out.Warning = err.Error()
	} else if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
