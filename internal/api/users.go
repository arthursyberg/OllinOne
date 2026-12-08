package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/arthursyberg/OllinOne/internal/identity"
)

// Users and Admins: invites, roles, password resets and the User list
// (Admin-only), plus joining from an invite and finishing a password reset
// (anyone holding the link).
func (s *server) routesUsers(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/users", s.adminOnly(s.listUsers))
	mux.HandleFunc("PUT "+Prefix+"/users/{username}/role", s.adminOnly(s.setRole))
	mux.HandleFunc("POST "+Prefix+"/users/{username}/password-reset", s.adminOnly(s.createPasswordReset))
	mux.HandleFunc("DELETE "+Prefix+"/users/{username}/second-factor", s.adminOnly(s.resetSecondFactor))
	mux.HandleFunc("GET "+Prefix+"/invites", s.adminOnly(s.listInvites))
	mux.HandleFunc("POST "+Prefix+"/invites", s.adminOnly(s.createInvite))
	mux.HandleFunc("DELETE "+Prefix+"/invites/{id}", s.adminOnly(s.revokeInvite))

	mux.HandleFunc("POST "+Prefix+"/join", s.join)
	mux.HandleFunc("POST "+Prefix+"/password-reset", s.completePasswordReset)
}

type userInfoJSON struct {
	Username     string     `json:"username"`
	Role         string     `json:"role"`
	SecondFactor bool       `json:"secondFactor"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastSignInAt *time.Time `json:"lastSignInAt"`
}

func toUserInfoJSON(u identity.UserInfo) userInfoJSON {
	return userInfoJSON{Username: u.Username, Role: string(u.Role), SecondFactor: u.SecondFactor,
		CreatedAt: u.CreatedAt, LastSignInAt: u.LastSignInAt}
}

// linkJSON is a one-time link for the Admin to pass on. The token sits in
// the URL's fragment, which browsers never send to a server.
type linkJSON struct {
	ID        int64     `json:"id,omitempty"`
	Token     string    `json:"token"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// toLinkJSON builds the link on the address the Admin reached the Hub at;
// Caddy only routes the Hub's own host names here.
func toLinkJSON(r *http.Request, page string, l identity.Link) linkJSON {
	return linkJSON{ID: l.ID, Token: l.Token, URL: "https://" + r.Host + page + "#" + l.Token, ExpiresAt: l.ExpiresAt}
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Identity.ListUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]userInfoJSON, len(users))
	for i, u := range users {
		out[i] = toUserInfoJSON(u)
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (s *server) setRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role string `json:"role"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u, err := s.Identity.SetRole(r.Context(), r.PathValue("username"), identity.Role(in.Role))
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserInfoJSON(u))
}

func (s *server) createPasswordReset(w http.ResponseWriter, r *http.Request) {
	l, err := s.Identity.CreatePasswordReset(r.Context(), currentUser(r), r.PathValue("username"))
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toLinkJSON(r, "/reset-password", l))
}

func (s *server) resetSecondFactor(w http.ResponseWriter, r *http.Request) {
	if err := s.Identity.ResetSecondFactor(r.Context(), r.PathValue("username")); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := s.Identity.ListInvites(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type inviteJSON struct {
		ID        int64     `json:"id"`
		CreatedBy string    `json:"createdBy"`
		CreatedAt time.Time `json:"createdAt"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	out := make([]inviteJSON, len(invites))
	for i, inv := range invites {
		out[i] = inviteJSON{ID: inv.ID, CreatedBy: inv.CreatedBy, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}

func (s *server) createInvite(w http.ResponseWriter, r *http.Request) {
	l, err := s.Identity.CreateInvite(r.Context(), currentUser(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toLinkJSON(r, "/join", l))
}

func (s *server) revokeInvite(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such invite")
		return
	}
	if err := s.Identity.RevokeInvite(r.Context(), id); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// join creates a User from an invite link and signs them in.
func (s *server) join(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	session, err := s.Identity.AcceptInvite(r.Context(), in.Token, in.Username, in.Password, r.UserAgent())
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	setSessionCookie(w, session)
	writeJSON(w, http.StatusCreated, toSessionJSON(session.User))
}

// completePasswordReset sets a new password from a reset link. The User
// then signs in as usual.
func (s *server) completePasswordReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.Identity.CompletePasswordReset(r.Context(), in.Token, in.Password); err != nil {
		s.identityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
