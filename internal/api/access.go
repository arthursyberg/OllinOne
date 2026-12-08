package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/access"
)

// Restrictions (Admin-only): who may open an installed App. By default
// every User may; an Admin may restrict an App to chosen Users. Everyone
// else does not see it in GET /apps and is refused at sign-in to it.
func (s *server) routesAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/apps/{id}/access", s.adminOnly(s.getAccess))
	mux.HandleFunc("PUT "+Prefix+"/apps/{id}/access", s.adminOnly(s.setAccess))
}

// accessJSON is an App's Restriction: {"restricted": false, "users": []}
// when every User may open it, or the usernames of those who may.
type accessJSON struct {
	Restricted bool     `json:"restricted"`
	Users      []string `json:"users"`
}

// installedApp answers 404 and false unless appID is installed.
func (s *server) installedApp(w http.ResponseWriter, r *http.Request, appID string) bool {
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
	writeError(w, http.StatusNotFound, "not_installed", "no App with this id is installed")
	return false
}

func (s *server) getAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.installedApp(w, r, id) {
		return
	}
	got, err := s.Access.Get(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, accessJSON{Restricted: got.Restricted, Users: got.Users})
}

// setAccess replaces an App's Restriction. With "restricted": false the
// App is open to every User again and "users" is ignored.
func (s *server) setAccess(w http.ResponseWriter, r *http.Request) {
	var in accessJSON
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !s.installedApp(w, r, id) {
		return
	}
	if !in.Restricted {
		in.Users = nil
	}
	got, err := s.Access.Set(r.Context(), id, access.Restriction{Restricted: in.Restricted, Users: in.Users})
	var unknown *access.UnknownUsersError
	switch {
	case errors.As(err, &unknown):
		writeError(w, http.StatusUnprocessableEntity, "unknown_user", unknown.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, accessJSON{Restricted: got.Restricted, Users: got.Users})
	}
}
