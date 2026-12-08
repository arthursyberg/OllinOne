package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func (s *server) routesApps(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/shop", s.adminOnly(s.getShop))
	mux.HandleFunc("POST "+Prefix+"/shop/refresh", s.adminOnly(s.refreshShop))
	mux.HandleFunc("GET "+Prefix+"/apps", s.signedIn(s.listApps))
	mux.HandleFunc("POST "+Prefix+"/apps", s.adminOnly(s.installApp))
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
	// KeptData says installing it picks up App Data it kept when it was
	// Uninstalled.
	KeptData bool          `json:"keptData"`
	Settings []settingJSON `json:"settings"`
}

// settingJSON is a setting the install screen asks the Admin for.
type settingJSON struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required"`
}

type appJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source"`
	URL     string `json:"url"`
	// SisterApp is the App's phone app, or null: an App with one offers
	// "Connect phone".
	SisterApp *apppackage.SisterApp `json:"sisterApp"`
}

func toAppJSON(a lifecycle.App) appJSON {
	return appJSON{ID: a.ID, Name: a.Name, Version: a.Version, Source: string(a.Source), URL: a.URL, SisterApp: a.SisterApp}
}

func (s *server) getShop(w http.ResponseWriter, r *http.Request) {
	listings, err := s.Shop.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	installed, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	kept, err := s.Lifecycle.HasKeptData(r.Context())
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
		settings := make([]settingJSON, 0, len(m.Settings))
		for _, st := range m.Settings {
			settings = append(settings, settingJSON{Key: st.Key, Label: st.Label, Type: st.Type, Default: st.Default, Required: st.Required})
		}
		out = append(out, shopAppJSON{
			ID: m.ID, Name: m.Name, Version: m.Version, Description: m.Description,
			Category: m.Category, License: m.License, Author: m.Author,
			Source: string(l.Source), Installed: isInstalled[m.ID], KeptData: kept[m.ID], Settings: settings,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *server) refreshShop(w http.ResponseWriter, r *http.Request) {
	if err := s.Shop.Refresh(r.Context()); err != nil {
		if s.Log != nil {
			s.Log.Warn("refreshing Sources", "err", err)
		}
		writeError(w, http.StatusBadGateway, "source_unreachable", "a Source could not be fetched; the Shop shows what was fetched before")
		return
	}
	s.getShop(w, r)
}

// listApps answers the installed Apps the signed-in User may open: their
// home screen. An Admin managing Apps asks for ?all=true, every installed
// App whoever may open it.
func (s *server) listApps(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "true" {
		s.adminOnly(s.listAllApps)(w, r)
		return
	}
	hidden, err := s.Restrictions.RestrictedOut(r.Context(), currentUser(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeApps(w, r, hidden)
}

func (s *server) listAllApps(w http.ResponseWriter, r *http.Request) { s.writeApps(w, r, nil) }

// writeApps answers the installed Apps but those in hidden.
func (s *server) writeApps(w http.ResponseWriter, r *http.Request, hidden map[string]bool) {
	apps, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]appJSON, 0, len(apps))
	for _, a := range apps {
		if !hidden[a.ID] {
			out = append(out, toAppJSON(a))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// installApp installs an App from the Shop with the settings the Admin
// filled in ({"appId": ..., "settings": {"KEY": value}}) and answers once
// it is up, or once a failed install has been rolled back.
func (s *server) installApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AppID    string         `json:"appId"`
		Settings map[string]any `json:"settings"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	app, err := s.Lifecycle.Install(r.Context(), in.AppID, in.Settings)
	var refused *lifecycle.RefusedError
	var badSettings *lifecycle.SettingsError
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, map[string]any{"app": toAppJSON(app)})
	case errors.Is(err, sources.ErrNotListed):
		writeError(w, http.StatusNotFound, "not_in_shop", "no Source lists an App with this id")
	case errors.As(err, &refused):
		writeError(w, http.StatusUnprocessableEntity, "package_refused", err.Error())
	case errors.As(err, &badSettings):
		writeError(w, http.StatusUnprocessableEntity, "invalid_settings", apppackage.FormatProblems(badSettings.Problems))
	case errors.Is(err, provisioner.ErrFull):
		writeError(w, http.StatusInsufficientStorage, "no_redis_database_free", "every Redis database the Hub has is in use")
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
