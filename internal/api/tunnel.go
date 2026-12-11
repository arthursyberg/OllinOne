package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/arthursyberg/OllinOne/internal/homenet"
	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
)

// The Tunnel and the steps of first-run setup that set it up.
//
//	GET  /tunnel              (Admin) its domain, tunnel id and whether it is connected;
//	                          there is no way to turn it off
//	POST /setup/tunnel        (Core's address, home) {"token": "<tunnel token or install command>"}
//	POST /setup/domain        (Core's address, home) {"domain": "example.com"}
//	POST /setup/verify        (Core's address, home) the link that carries the browser to
//	                          https://hub.<domain>/setup?token=<one-time setup token>
//	POST /setup/claim         (through the Tunnel) {"token": "..."}: verifies the Tunnel and
//	                          gives this browser the setup claim, which creating the first
//	                          Admin and a Hub Restore ask for
func (s *server) routesTunnel(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/tunnel", s.adminOnly(s.getTunnel))
	mux.HandleFunc("POST "+Prefix+"/setup/tunnel", s.atCoreFromHome(s.setupTunnelToken))
	mux.HandleFunc("POST "+Prefix+"/setup/domain", s.atCoreFromHome(s.setupTunnelDomain))
	mux.HandleFunc("POST "+Prefix+"/setup/verify", s.atCoreFromHome(s.setupLink))
	mux.HandleFunc("POST "+Prefix+"/setup/claim", s.claimSetup)
}

// tunnelOrigin is the service the Admin points the tunnel's public
// hostnames at in the Cloudflare dashboard: Caddy's server for the Tunnel.
var tunnelOrigin = fmt.Sprintf("http://caddy:%d", router.TunnelPort)

// setupClaimCookie holds the setup claim of the browser that arrived
// through the Tunnel with the setup link.
const setupClaimCookie = "ollinone_setup_claim"

// The steps of first-run setup, in order. The first three are taken at
// the Core's own address, the fourth at https://hub.<domain>.
const (
	stepTunnel = "tunnel" // paste the tunnel token
	stepDomain = "domain" // type the domain
	stepVerify = "verify" // add the routes, then follow the setup link
	stepAdmin  = "admin"  // create the first Admin, or start a Hub Restore
	stepDone   = "done"
)

// setupStep is where first-run setup stands, worked out from what is
// saved, so a restarted Hub resumes at the same step.
func (s *server) setupStep(ctx context.Context) (string, tunnel.Status, error) {
	open, err := s.Identity.SetupOpen(ctx)
	if err != nil || !open {
		st, serr := s.Tunnel.Status(ctx)
		return stepDone, st, errors.Join(err, serr)
	}
	st, err := s.Tunnel.Status(ctx)
	switch {
	case err != nil:
		return "", st, err
	case !st.Token:
		return stepTunnel, st, nil
	case st.Domain == "":
		return stepDomain, st, nil
	case !st.Verified:
		return stepVerify, st, nil
	default:
		return stepAdmin, st, nil
	}
}

// door is the door r reached the Hub by (router.DoorCore, DoorTunnel or
// DoorInternal), as Caddy says; "" for a request that did not come through
// Caddy.
func (s *server) door(r *http.Request) string {
	if !homenet.FromProxy(r, s.Proxies) {
		return ""
	}
	return r.Header.Get(router.DoorHeader)
}

// coreDoor serves only first-run setup at the Core's own address, and
// once setup is done only Tunnel Repair (see serveTunnelRepair): browsers
// are sent to the Hub's address through the Tunnel otherwise. The health
// endpoint answers there always.
func (s *server) coreDoor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if s.door(r) != router.DoorCore || p == Prefix+"/health" {
			next.ServeHTTP(w, r)
			return
		}
		step, st, err := s.setupStep(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if step == stepDone {
			if s.serveTunnelRepair(next, w, r) {
				return
			}
			if st.Domain == "" {
				writeError(w, http.StatusNotFound, "not_found", "the Hub is not served at this address")
				return
			}
			// Never from a browser's cache: it would hide Tunnel Repair
			// from an Admin who opened this address before.
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, tunnel.HubURL(st.Domain)+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
		setup := p == Prefix+"/setup" || strings.HasPrefix(p, Prefix+"/setup/")
		frontEnd := !strings.HasPrefix(p, Prefix+"/") && !strings.HasPrefix(p, oidcprovider.Path+"/")
		if !setup && !frontEnd {
			writeError(w, http.StatusNotFound, "not_found", "only first-run setup is served at the Core's own address")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// internalDoor serves only the OpenID Connect Provider, and the health
// endpoint, inside the Core: Apps' servers reach the issuer there over
// plain HTTP, and nothing else of the Hub. Its discovery document names
// the endpoints Apps' servers call at that same address, and keeps the
// one issuer, and the endpoints browsers open, at https://hub.<domain>.
func (s *server) internalDoor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case s.door(r) != router.DoorInternal || p == Prefix+"/health":
			next.ServeHTTP(w, r)
		case s.OIDC != nil && strings.HasPrefix(p, oidcprovider.Path+"/"):
			s.OIDC.ServeInternal(w, r)
		default:
			writeError(w, http.StatusNotFound, "not_found", "inside the Core the Hub serves only its OpenID Connect issuer")
		}
	})
}

// atCoreFromHome refuses requests that do not come to the Core's own
// address from the home network: the Tunnel steps of first-run setup.
func (s *server) atCoreFromHome(next http.HandlerFunc) http.HandlerFunc {
	return s.homeDoorOnly("this step of setup", "first-run setup", next)
}

// homeDoorOnly refuses requests that do not come to the Core's own
// address from the home network, naming what is served only there: the
// Tunnel steps of first-run setup, and Tunnel Repair.
func (s *server) homeDoorOnly(what, whole string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.door(r) != router.DoorCore {
			writeError(w, http.StatusForbidden, "not_at_core_address", what+" is only at the Core's own address, on the home network")
			return
		}
		if !s.Home.FromHome(r, s.Proxies) {
			writeError(w, http.StatusForbidden, "not_home_network", whole+" is only reachable from the home network")
			return
		}
		next(w, r)
	}
}

// claimedOnly refuses requests that do not come through the Tunnel from
// the browser holding the setup claim: the only one that may create the
// first Admin or start a Hub Restore.
func (s *server) claimedOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.throughTunnel(w, r) {
			return
		}
		ok, err := s.claimed(r)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if !ok {
			writeError(w, http.StatusForbidden, "setup_not_claimed",
				"open setup at the Core's own address on your home network, and follow its link here")
			return
		}
		next(w, r)
	}
}

// throughTunnel refuses, and reports false for, a request that did not
// come through the Tunnel: the steps of setup at https://hub.<domain>.
func (s *server) throughTunnel(w http.ResponseWriter, r *http.Request) bool {
	if s.door(r) != router.DoorTunnel {
		writeError(w, http.StatusForbidden, "not_through_tunnel", "this step of setup is only at the Hub's address, through the Tunnel")
		return false
	}
	return true
}

// claimed reports whether r carries the setup claim.
func (s *server) claimed(r *http.Request) (bool, error) {
	c, err := r.Cookie(setupClaimCookie)
	if err != nil {
		return false, nil
	}
	return s.Tunnel.Claimed(r.Context(), c.Value)
}

func (s *server) setupTunnelToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := s.Tunnel.Connect(r.Context(), in.Token); err != nil {
		s.tunnelError(w, r, err)
		return
	}
	s.getSetup(w, r)
}

func (s *server) setupTunnelDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := s.Tunnel.SetDomain(r.Context(), in.Domain); err != nil {
		s.tunnelError(w, r, err)
		return
	}
	s.getSetup(w, r)
}

func (s *server) setupLink(w http.ResponseWriter, r *http.Request) {
	token, err := s.Tunnel.NewSetupToken(r.Context())
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	domain, err := s.Tunnel.Domain(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": tunnel.HubURL(domain) + "/setup?token=" + token})
}

func (s *server) claimSetup(w http.ResponseWriter, r *http.Request) {
	if !s.throughTunnel(w, r) {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	open, err := s.Identity.SetupOpen(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !open {
		writeError(w, http.StatusConflict, "setup_completed", "this Hub is already set up")
		return
	}
	claim, err := s.Tunnel.Arrive(r.Context(), in.Token)
	if err != nil {
		s.tunnelError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: setupClaimCookie, Value: claim, Path: "/", MaxAge: 24 * 60 * 60,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	// Answer as the claimed browser sees setup from now on.
	r.Header.Del("Cookie")
	r.AddCookie(&http.Cookie{Name: setupClaimCookie, Value: claim})
	s.getSetup(w, r)
}

func (s *server) tunnelError(w http.ResponseWriter, r *http.Request, err error) {
	var check *tunnel.CheckError
	switch {
	case errors.Is(err, tunnel.ErrBadToken):
		writeError(w, http.StatusBadRequest, "bad_token", err.Error())
	case errors.Is(err, tunnel.ErrBadDomain):
		writeError(w, http.StatusBadRequest, "bad_domain", err.Error())
	case errors.Is(err, tunnel.ErrNoToken), errors.Is(err, tunnel.ErrNoDomain), errors.Is(err, tunnel.ErrVerified),
		errors.Is(err, tunnel.ErrNotVerified), errors.Is(err, tunnel.ErrNotSetUp):
		writeError(w, http.StatusConflict, "wrong_step", err.Error())
	case errors.Is(err, tunnel.ErrNoChange):
		writeError(w, http.StatusBadRequest, "no_change", err.Error())
	case errors.Is(err, tunnel.ErrOtherTunnel):
		writeError(w, http.StatusBadRequest, "other_tunnel", err.Error())
	case errors.Is(err, tunnel.ErrChangeUnderWay), errors.Is(err, tunnel.ErrChangeCalledOff):
		writeError(w, http.StatusConflict, "change_not_possible", err.Error())
	case errors.Is(err, tunnel.ErrNoChangeYet), errors.Is(err, tunnel.ErrNotUnderWay):
		writeError(w, http.StatusNotFound, "no_tunnel_change", err.Error())
	case errors.Is(err, tunnel.ErrChangeConnecting):
		writeError(w, http.StatusConflict, "change_connecting", err.Error())
	case errors.Is(err, tunnel.ErrBadChangeLink):
		writeError(w, http.StatusGone, "link_invalid", err.Error())
	case errors.Is(err, tunnel.ErrBadSetupToken):
		writeError(w, http.StatusGone, "setup_token_invalid", err.Error())
	case errors.As(err, &check):
		var e struct {
			apiError
			Logs []string `json:"logs"`
		}
		e.Error.Code = "tunnel_not_connected"
		e.Error.Message = check.Error()
		e.Logs = check.Logs
		if e.Logs == nil {
			e.Logs = []string{}
		}
		writeJSON(w, http.StatusBadGateway, e)
	default:
		s.internalError(w, r, err)
	}
}

type tunnelJSON struct {
	Domain    string `json:"domain,omitempty"`
	TunnelID  string `json:"tunnelId,omitempty"`
	Connected bool   `json:"connected"`
	// HubURL is the Hub's address, once a domain is set.
	HubURL string `json:"hubUrl,omitempty"`
	// Origin is the service the tunnel's public hostnames point at.
	Origin string `json:"origin"`
}

func toTunnelJSON(st tunnel.Status) tunnelJSON {
	out := tunnelJSON{Domain: st.Domain, TunnelID: st.TunnelID, Connected: st.Connected, Origin: tunnelOrigin}
	if st.Domain != "" {
		out.HubURL = tunnel.HubURL(st.Domain)
	}
	return out
}

func (s *server) getTunnel(w http.ResponseWriter, r *http.Request) {
	st, err := s.Tunnel.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTunnelJSON(st))
}

// routeJSON is a public hostname the Admin adds to the tunnel in the
// Cloudflare dashboard.
type routeJSON struct {
	Hostname string `json:"hostname"`
	Service  string `json:"service"`
}

// tunnelRoutes are the two routes the Tunnel needs under domain: the Hub,
// and every App one level down.
func tunnelRoutes(domain string) []routeJSON {
	return []routeJSON{
		{Hostname: tunnel.HubHost(domain), Service: tunnelOrigin},
		{Hostname: "*." + domain, Service: tunnelOrigin},
	}
}
