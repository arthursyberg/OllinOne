package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
)

// An App signing a User in sends their browser to the Hub's OIDC
// authorization endpoint, which sends it on to the front end's
// /app-sign-in page with the sign-in request's id. The page signs the
// User in at the Hub if need be, then calls this endpoint, whose answer
// says where to send the browser: back through the Provider to the App.
//
// Only the browser that started the sign-in may approve it: the Provider
// gave that browser a cookie, sent only to this endpoint.
//
// The step runs as a same-origin API call, not as a cookie read on the
// redirect itself, because the Hub's session cookie is SameSite=Strict and
// browsers withhold it on a redirect chain that an App's page started.
func (s *server) routesAppSignIn(mux *http.ServeMux) {
	mux.HandleFunc("POST "+Prefix+"/app-sign-in", s.signedIn(s.appSignIn))
}

func (s *server) appSignIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Request string `json:"request"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var binding string
	if c, err := r.Cookie(oidcprovider.BindingCookie(in.Request)); err == nil {
		binding = c.Value
	}
	next, err := s.OIDC.Approve(r.Context(), in.Request, binding, currentUser(r))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"redirect": next})
	case errors.Is(err, oidcprovider.ErrNotAllowed):
		writeError(w, http.StatusForbidden, "app_not_allowed", err.Error())
	case errors.Is(err, oidcprovider.ErrRequestInvalid):
		writeError(w, http.StatusNotFound, "sign_in_request_invalid", err.Error())
	default:
		s.internalError(w, r, err)
	}
}
