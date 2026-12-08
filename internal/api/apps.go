package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/sources"
)

func (s *server) routesApps(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/shop", s.signedIn(s.adminOnly(s.getShop)))
	mux.HandleFunc("POST "+Prefix+"/shop/refresh", s.signedIn(s.adminOnly(s.refreshShop)))
	mux.HandleFunc("GET "+Prefix+"/apps", s.signedIn(s.listApps))
	mux.HandleFunc("POST "+Prefix+"/apps", s.signedIn(s.adminOnly(s.installApp)))
}

// adminOnly refuses requests from Users who are not Admins. Wrap it in
// signedIn.
func (s *server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != identity.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin_only", "only Admins can do this")
			return
		}
		next(w, r)
	}
}

type shopAppJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Category    string `json:"category"`
	License     string `json:"license"`
	Author      string `json:"author"`
	Source      string `json:"source"`
	Installed   bool   `json:"installed"`
}

type appJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source"`
	URL     string `json:"url"`
}

func toAppJSON(a lifecycle.App) appJSON {
	return appJSON{ID: a.ID, Name: a.Name, Version: a.Version, Source: string(a.Source), URL: a.URL}
}

func (s *server) getShop(w http.ResponseWriter, r *http.Request) {
	listings, err := s.Catalog.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	installed, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	isInstalled := map[string]bool{}
	for _, a := range installed {
		isInstalled[a.ID] = true
	}
	out := make([]shopAppJSON, 0, len(listings))
	for _, l := range listings {
		m := l.Manifest
		out = append(out, shopAppJSON{
			ID: m.ID, Name: m.Name, Version: m.Version, Description: m.Description,
			Category: m.Category, License: m.License, Author: m.Author,
			Source: string(l.Source), Installed: isInstalled[m.ID],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *server) refreshShop(w http.ResponseWriter, r *http.Request) {
	if err := s.Catalog.Refresh(r.Context()); err != nil {
		if s.Log != nil {
			s.Log.Warn("refreshing Sources", "err", err)
		}
		writeError(w, http.StatusBadGateway, "source_unreachable", "a Source could not be fetched; the Shop shows what was fetched before")
		return
	}
	s.getShop(w, r)
}

func (s *server) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]appJSON, 0, len(apps))
	for _, a := range apps {
		out = append(out, toAppJSON(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// installApp installs an App from the Shop and answers once it is up, or
// once a failed install has been rolled back.
func (s *server) installApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AppID string `json:"appId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	app, err := s.Lifecycle.Install(r.Context(), in.AppID)
	var refused *lifecycle.RefusedError
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, map[string]any{"app": toAppJSON(app)})
	case errors.Is(err, sources.ErrNotListed):
		writeError(w, http.StatusNotFound, "not_in_shop", "no Source lists an App with this id")
	case errors.As(err, &refused):
		writeError(w, http.StatusUnprocessableEntity, "package_refused", err.Error())
	case errors.Is(err, provisioner.ErrUnsupported):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_need", err.Error())
	case errors.Is(err, lifecycle.ErrAlreadyInstalled):
		writeError(w, http.StatusConflict, "already_installed", "this App is already installed")
	case errors.Is(err, lifecycle.ErrAddressTaken):
		writeError(w, http.StatusConflict, "address_taken", "another installed App already has this App's address")
	case errors.Is(err, lifecycle.ErrNoAppDomain):
		writeError(w, http.StatusConflict, "no_app_domain", err.Error())
	default:
		if s.Log != nil {
			s.Log.Error("install failed", "app", in.AppID, "err", err)
		}
		writeError(w, http.StatusBadGateway, "install_failed", "the install failed and was rolled back: "+err.Error())
	}
}
