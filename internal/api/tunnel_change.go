package api

import (
	"errors"
	"net/http"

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
func (s *server) routesTunnelChange(mux *http.ServeMux) {
	mux.HandleFunc("POST "+Prefix+"/tunnel/change", s.adminOnly(s.startTunnelChange))
	mux.HandleFunc("GET "+Prefix+"/tunnel/change", s.adminOnly(s.getTunnelChange))
	mux.HandleFunc("DELETE "+Prefix+"/tunnel/change", s.adminOnly(s.cancelTunnelChange))
	mux.HandleFunc("POST "+Prefix+"/tunnel/change/verify", s.verifyTunnelChange)
}

// tunnelChangePath is the front end's page a change's link opens.
const tunnelChangePath = "/tunnel-change"

type tunnelChangeJSON struct {
	State    tunnel.ChangeState `json:"state"`
	Domain   string             `json:"domain"`
	TunnelID string             `json:"tunnelId"`
	HubURL   string             `json:"hubUrl"`
	// Routes are the routes the changed Tunnel needs in the Cloudflare
	// dashboard.
	Routes []routeJSON `json:"routes"`
	// URL is the link a browser must follow; only in the answer that
	// starts the change.
	URL   string   `json:"url,omitempty"`
	Logs  []string `json:"logs,omitempty"`
	Error string   `json:"error,omitempty"`
}

func toTunnelChangeJSON(c tunnel.Change) tunnelChangeJSON {
	return tunnelChangeJSON{State: c.State, Domain: c.Domain, TunnelID: c.TunnelID, HubURL: tunnel.HubURL(c.Domain),
		Routes: tunnelRoutes(c.Domain), Logs: c.Logs, Error: c.Error}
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
		s.tunnelChangeError(w, r, err)
		return
	}
	out := toTunnelChangeJSON(c)
	out.URL = tunnel.HubURL(c.Domain) + tunnelChangePath + "?token=" + link
	writeJSON(w, http.StatusAccepted, out)
}

func (s *server) getTunnelChange(w http.ResponseWriter, r *http.Request) {
	c, err := s.Tunnel.CurrentChange()
	if err != nil {
		s.tunnelChangeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelChangeJSON(c))
}

func (s *server) cancelTunnelChange(w http.ResponseWriter, r *http.Request) {
	c, err := s.Tunnel.CancelChange()
	if err != nil {
		s.tunnelChangeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelChangeJSON(c))
}

func (s *server) verifyTunnelChange(w http.ResponseWriter, r *http.Request) {
	if s.door(r) != router.DoorTunnel {
		writeError(w, http.StatusForbidden, "not_through_tunnel", "a change of the Tunnel is verified only through the Tunnel")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	st, err := s.Tunnel.FinishChange(r.Context(), in.Token, r.Host)
	if err != nil {
		s.tunnelChangeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelJSON(st))
}

func (s *server) tunnelChangeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, tunnel.ErrNoChange):
		writeError(w, http.StatusBadRequest, "no_change", err.Error())
	case errors.Is(err, tunnel.ErrNotSetUp), errors.Is(err, tunnel.ErrChangeUnderWay):
		writeError(w, http.StatusConflict, "change_not_possible", err.Error())
	case errors.Is(err, tunnel.ErrNoChangeYet), errors.Is(err, tunnel.ErrNotUnderWay):
		writeError(w, http.StatusNotFound, "no_tunnel_change", err.Error())
	case errors.Is(err, tunnel.ErrBadChangeToken):
		writeError(w, http.StatusGone, "change_token_invalid", err.Error())
	case errors.Is(err, tunnel.ErrChangeConnecting):
		writeError(w, http.StatusConflict, "change_connecting", err.Error())
	case errors.Is(err, tunnel.ErrWrongAddress):
		writeError(w, http.StatusForbidden, "wrong_address", err.Error())
	default:
		s.tunnelError(w, r, err)
	}
}
