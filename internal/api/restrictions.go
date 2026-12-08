package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/restrictions"
)

// Restrictions (Admin-only): who may open an installed App. By default
// every User may; an Admin may restrict an App to chosen Users. Everyone
// else does not see it in GET /apps and is refused at sign-in to it.
func (s *server) routesRestrictions(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/apps/{id}/restriction", s.adminOnly(s.getRestriction))
	mux.HandleFunc("PUT "+Prefix+"/apps/{id}/restriction", s.adminOnly(s.setRestriction))
}

// restrictionJSON is an App's Restriction: {"restricted": false, "users": []}
// when every User may open it, or the usernames of those who may.
type restrictionJSON struct {
	Restricted bool     `json:"restricted"`
	Users      []string `json:"users"`
}

// requireInstalled answers 404 and false unless appID is installed.
func (s *server) requireInstalled(w http.ResponseWriter, r *http.Request, appID string) bool {
	apps, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	for _, a := range apps {
		if a.ID == appID {
			return true
		}
	}
	writeError(w, http.StatusNotFound, "not_installed", "no installed App has this id")
	return false
}

func (s *server) getRestriction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.requireInstalled(w, r, id) {
		return
	}
	got, err := s.Restrictions.Get(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, restrictionJSON{Restricted: got.Restricted, Users: got.Users})
}

// setRestriction replaces an App's Restriction. With "restricted": false the
// App is open to every User again and "users" is ignored.
func (s *server) setRestriction(w http.ResponseWriter, r *http.Request) {
	var in restrictionJSON
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !s.requireInstalled(w, r, id) {
		return
	}
	if !in.Restricted {
		in.Users = nil
	}
	got, err := s.Restrictions.Set(r.Context(), id, restrictions.Restriction{Restricted: in.Restricted, Users: in.Users})
	var unknown *restrictions.UnknownUsersError
	switch {
	case errors.As(err, &unknown):
		writeError(w, http.StatusUnprocessableEntity, "unknown_user", unknown.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, restrictionJSON{Restricted: got.Restricted, Users: got.Users})
	}
}
