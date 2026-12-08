package api

import (
	"net/http"
	"strconv"
	"time"
)

// The signed-in User's own security: password, second factor and the
// places they are signed in.
func (s *server) routesMe(mux *http.ServeMux) {
	mux.HandleFunc("PUT "+Prefix+"/me/password", s.signedIn(s.changePassword))
	mux.HandleFunc("POST "+Prefix+"/me/second-factor", s.signedIn(s.startSecondFactor))
	mux.HandleFunc("POST "+Prefix+"/me/second-factor/confirm", s.signedIn(s.confirmSecondFactor))
	mux.HandleFunc("DELETE "+Prefix+"/me/second-factor", s.signedIn(s.turnOffSecondFactor))
	mux.HandleFunc("GET "+Prefix+"/me/sessions", s.signedIn(s.listSessions))
	mux.HandleFunc("DELETE "+Prefix+"/me/sessions/{id}", s.signedIn(s.revokeSession))
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	return ""
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.Identity.ChangePassword(r.Context(), currentUser(r), in.CurrentPassword, in.NewPassword, sessionToken(r))
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// startSecondFactor hands out a new authenticator secret, both as text
// and as the otpauth:// URI a QR code holds.
func (s *server) startSecondFactor(w http.ResponseWriter, r *http.Request) {
	e, err := s.Identity.StartSecondFactor(r.Context(), currentUser(r), "OllinOne "+r.Host)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"secret": e.Secret, "uri": e.URI})
}

func (s *server) confirmSecondFactor(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.Identity.ConfirmSecondFactor(r.Context(), currentUser(r), in.Code); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) turnOffSecondFactor(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.Identity.TurnOffSecondFactor(r.Context(), currentUser(r), in.Code); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.Identity.ListSessions(r.Context(), currentUser(r), sessionToken(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type sessionInfoJSON struct {
		ID         int64     `json:"id"`
		Current    bool      `json:"current"`
		Device     string    `json:"device"`
		CreatedAt  time.Time `json:"createdAt"`
		LastSeenAt time.Time `json:"lastSeenAt"`
	}
	out := make([]sessionInfoJSON, len(sessions))
	for i, se := range sessions {
		out[i] = sessionInfoJSON{ID: se.ID, Current: se.Current, Device: se.UserAgent,
			CreatedAt: se.CreatedAt, LastSeenAt: se.LastSeenAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *server) revokeSession(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	if err := s.Identity.RevokeSession(r.Context(), currentUser(r), id); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
