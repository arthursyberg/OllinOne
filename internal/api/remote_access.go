package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/remoteaccess"
	"github.com/arthursyberg/OllinOne/internal/router"
)

// Remote access through Cloudflare Tunnel (Admin-only).
//
//	GET    /remote-access  whether it is on, under which domain, and whether the tunnel is connected
//	PUT    /remote-access  turn it on: {"domain": "example.com", "token": "<tunnel token>"};
//	                       both may be left out to turn it on again as it was last set up
//	DELETE /remote-access  turn it off
func (s *server) routesRemoteAccess(mux *http.ServeMux) {
	if s.RemoteAccess == nil {
		return
	}
	mux.HandleFunc("GET "+Prefix+"/remote-access", s.adminOnly(s.getRemoteAccess))
	mux.HandleFunc("PUT "+Prefix+"/remote-access", s.adminOnly(s.turnOnRemoteAccess))
	mux.HandleFunc("DELETE "+Prefix+"/remote-access", s.adminOnly(s.turnOffRemoteAccess))
}

// tunnelOrigin is the service the Admin points the tunnel's public
// hostnames at in the Cloudflare dashboard: Caddy's server for the tunnel.
var tunnelOrigin = fmt.Sprintf("http://caddy:%d", router.RemotePort)

type remoteAccessJSON struct {
	On        bool   `json:"on"`
	Domain    string `json:"domain,omitempty"`
	TunnelID  string `json:"tunnelId,omitempty"`
	Connected bool   `json:"connected"`
	// HubURL is the Hub's remote address, once a domain is set.
	HubURL string `json:"hubUrl,omitempty"`
	// Origin is the service the tunnel's public hostnames point at.
	Origin string `json:"origin"`
}

func toRemoteAccessJSON(st remoteaccess.Status) remoteAccessJSON {
	out := remoteAccessJSON{On: st.On, Domain: st.Domain, TunnelID: st.TunnelID, Connected: st.Connected, Origin: tunnelOrigin}
	if st.Domain != "" {
		out.HubURL = "https://" + remoteaccess.HubHost(st.Domain)
	}
	return out
}

func (s *server) getRemoteAccess(w http.ResponseWriter, r *http.Request) {
	st, err := s.RemoteAccess.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toRemoteAccessJSON(st))
}

func (s *server) turnOnRemoteAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
		Token  string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	st, err := s.RemoteAccess.TurnOn(r.Context(), in.Domain, in.Token)
	var check *remoteaccess.CheckError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, toRemoteAccessJSON(st))
	case errors.Is(err, remoteaccess.ErrBadToken):
		writeError(w, http.StatusBadRequest, "bad_token", err.Error())
	case errors.Is(err, remoteaccess.ErrBadDomain):
		writeError(w, http.StatusBadRequest, "bad_domain", err.Error())
	case errors.Is(err, remoteaccess.ErrNotSetUp):
		writeError(w, http.StatusBadRequest, "not_set_up", err.Error())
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

func (s *server) turnOffRemoteAccess(w http.ResponseWriter, r *http.Request) {
	st, err := s.RemoteAccess.TurnOff(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toRemoteAccessJSON(st))
}
