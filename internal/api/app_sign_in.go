package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
)

// An App signing a User in sends their browser to the Hub's OIDC
// authorization endpoint, which sends it on to the front end's
// /app-sign-in page with the sign-in request's id. The page signs the
// User in at the Hub if need be, then approves the sign-in here. The
// answer says where to send the browser: back through the Provider to the
// App.
//
// A phone's Sister App signs in the same way, but the page must ask the
// User first, whoever the browser is already signed in as: it reads what
// the request is for here, and approving it must say that the User agreed and
// whom the question named. The answer then is the Sister App's own address.
//
// Only the browser that started the sign-in may read or approve it: the
// Provider gave that browser a cookie, sent only to these endpoints.
//
// The step runs as a same-origin API call, not as a cookie read on the
// redirect itself, because the Hub's session cookie is SameSite=Strict and
// browsers withhold it on a redirect chain that an App's page started.
func (s *server) routesAppSignIn(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/app-sign-in/{id}", s.getAppSignIn)
	mux.HandleFunc("POST "+Prefix+"/app-sign-in", s.signedIn(s.appSignIn))
}

type appSignInJSON struct {
	AppID   string `json:"appId"`
	AppName string `json:"appName"`
	// Phone is whether a phone's Sister App is asking. DeviceName is then
	// the phone's name, and Cancel where the browser goes if the User does
	// not agree.
	Phone      bool   `json:"phone"`
	DeviceName string `json:"deviceName,omitempty"`
	Cancel     string `json:"cancel,omitempty"`
}

// getAppSignIn says what a sign-in request is for, whether or not anyone
// is signed in yet.
func (s *server) getAppSignIn(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	in, err := s.OIDC.PurposeOf(r.Context(), id, bindingOf(r, id))
	if err != nil {
		s.appSignInError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, appSignInJSON{AppID: in.AppID, AppName: in.AppName, Phone: in.Phone,
		DeviceName: in.DeviceName, Cancel: in.Cancel})
}

// bindingOf is what the browser holds to show it started the sign-in
// request id, or "".
func bindingOf(r *http.Request, id string) string {
	c, err := r.Cookie(oidcprovider.BindingCookie(id))
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *server) appSignIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Request string `json:"request"`
		// Confirmed says the User agreed to sign the phone in.
		Confirmed bool `json:"confirmed"`
		// Username is the User the question about the phone named.
		Username string `json:"username"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	next, err := s.OIDC.Approve(r.Context(), in.Request, bindingOf(r, in.Request), currentUser(r), in.Confirmed, in.Username)
	if err != nil {
		s.appSignInError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"redirect": next})
}

func (s *server) appSignInError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, oidcprovider.ErrNotConfirmed):
		writeError(w, http.StatusUnprocessableEntity, "confirmation_required", err.Error())
	case errors.Is(err, oidcprovider.ErrOtherUser):
		writeError(w, http.StatusConflict, "user_changed", err.Error())
	case errors.Is(err, oidcprovider.ErrNotAllowed):
		writeError(w, http.StatusForbidden, "app_not_allowed", err.Error())
	case errors.Is(err, oidcprovider.ErrRequestInvalid):
		writeError(w, http.StatusNotFound, "sign_in_request_invalid", err.Error())
	default:
		s.internalError(w, r, err)
	}
}
