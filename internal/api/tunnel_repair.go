package api

import (
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
)

// Tunnel Repair: a new tunnel token, and maybe a new domain, for a Hub
// whose Tunnel has been down too long for anyone to reach it. It is served
// at the Core's own address, from the home network only, and only while
// the Tunnel is down past the threshold (see tunnel.Service.RepairOpen);
// the rest of the time that address serves nothing of the Hub. It asks
// for the Recovery Kit's recovery code, never a password, since plain
// HTTP crosses the home network unencrypted.
//
//	GET  /tunnel-repair         (Core's address, home) {"open": bool, ...}: whether it is
//	                            offered, and the Change waiting for its link
//	POST /tunnel-repair         (Core's address, home, open) {"recoveryCode", "token", "domain"?}:
//	                            checks the code, then the token as setup does; answers
//	                            the routes to add and the link that proves them
//	POST /tunnel-repair/link    (Core's address, home, open) a new link for the waiting Change
//	POST /tunnel-repair/verify  (through the Tunnel) {"token": "..."}: the link arrived, so
//	                            the Change is saved
func (s *server) routesTunnelRepair(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/tunnel-repair", s.atCoreFromHomeOnly(s.getTunnelRepair))
	mux.HandleFunc("POST "+Prefix+"/tunnel-repair", s.atCoreFromHomeOnly(s.repairOpenOnly(s.repairTunnel)))
	mux.HandleFunc("POST "+Prefix+"/tunnel-repair/link", s.atCoreFromHomeOnly(s.repairOpenOnly(s.repairLink)))
	mux.HandleFunc("POST "+Prefix+"/tunnel-repair/verify", s.verifyTunnelRepair)
}

// repairPage is the front end's Tunnel Repair page, and repairLinkPath
// where a Change's link sends the browser, through the Tunnel.
const (
	repairPage     = "/tunnel-repair"
	repairLinkPath = "/tunnel-repair"
)

// atCoreFromHomeOnly refuses requests that do not come to the Core's own
// address from the home network.
func (s *server) atCoreFromHomeOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.homeDoorOnly("Tunnel Repair", "Tunnel Repair", next)
}

// repairOpenOnly refuses requests while Tunnel Repair is closed.
func (s *server) repairOpenOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		open, err := s.repairOpen(r)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if !open {
			writeError(w, http.StatusConflict, "tunnel_repair_closed",
				"Tunnel Repair opens only once the Tunnel has been down for a few minutes")
			return
		}
		next(w, r)
	}
}

// repairOpen reports whether Tunnel Repair is offered: once first-run
// setup is done, and while the Tunnel is down past the threshold.
func (s *server) repairOpen(r *http.Request) (bool, error) {
	open, err := s.Identity.SetupOpen(r.Context())
	if err != nil || open {
		return false, err
	}
	return s.Tunnel.RepairOpen(r.Context())
}

// serveTunnelRepair serves what the Core's own address offers once setup
// is done: Tunnel Repair's endpoints, whose handlers check the rest, and,
// while it is open and only to the home network, the front end, every
// page of which is Tunnel Repair's. It reports whether it answered.
func (s *server) serveTunnelRepair(next http.Handler, w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p == Prefix+"/tunnel-repair" || strings.HasPrefix(p, Prefix+"/tunnel-repair/") {
		next.ServeHTTP(w, r)
		return true
	}
	if strings.HasPrefix(p, Prefix+"/") || !s.Home.FromHome(r, s.Proxies) {
		return false
	}
	open, err := s.repairOpen(r)
	if err != nil {
		s.internalError(w, r, err)
		return true
	}
	if !open {
		return false
	}
	// The page and its files; any other page is the repair page.
	if p != repairPage && path.Ext(p) == "" {
		http.Redirect(w, r, repairPage, http.StatusFound)
		return true
	}
	w.Header().Set("Cache-Control", "no-store")
	next.ServeHTTP(w, r)
	return true
}

type tunnelRepairJSON struct {
	Open   bool   `json:"open"`
	Domain string `json:"domain,omitempty"`
	HubURL string `json:"hubUrl,omitempty"`
	// Change is the Change waiting for its link, if any (without the link,
	// which was shown when it began).
	Change *changeJSON `json:"change,omitempty"`
}

type changeJSON struct {
	Domain  string      `json:"domain"`
	HubURL  string      `json:"hubUrl"`
	Routes  []routeJSON `json:"routes"`
	Expires time.Time   `json:"expiresAt"`
	// URL is the link that proves the routes work, when it is shown.
	URL string `json:"url,omitempty"`
}

func toChangeJSON(c tunnel.Change) *changeJSON {
	out := &changeJSON{Domain: c.Domain, HubURL: tunnel.HubURL(c.Domain), Routes: tunnelRoutes(c.Domain), Expires: c.Expires}
	if c.Link != "" {
		out.URL = tunnel.HubURL(c.Domain) + repairLinkPath + "?token=" + c.Link
	}
	return out
}

func (s *server) getTunnelRepair(w http.ResponseWriter, r *http.Request) {
	open, err := s.repairOpen(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := tunnelRepairJSON{Open: open}
	if domain, err := s.Tunnel.Domain(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if domain != "" {
		out.Domain, out.HubURL = domain, tunnel.HubURL(domain)
	}
	if open {
		c, ok, err := s.Tunnel.PendingChange(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if ok {
			out.Change = toChangeJSON(c)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) repairTunnel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RecoveryCode string `json:"recoveryCode"`
		Token        string `json:"token"`
		Domain       string `json:"domain"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	switch err := s.Identity.CheckRecoveryCode(r.Context(), in.RecoveryCode); {
	case errors.Is(err, identity.ErrBadRecoveryCode):
		writeError(w, http.StatusUnauthorized, "bad_recovery_code", err.Error())
		return
	case errors.Is(err, identity.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", err.Error())
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	c, err := s.Tunnel.BeginChange(r.Context(), in.Token, in.Domain)
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"change": toChangeJSON(c)})
}

func (s *server) repairLink(w http.ResponseWriter, r *http.Request) {
	c, err := s.Tunnel.RenewChangeLink(r.Context())
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"change": toChangeJSON(c)})
}

func (s *server) verifyTunnelRepair(w http.ResponseWriter, r *http.Request) {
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
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelJSON(st))
}
