package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/lifecycle"
)

// Uninstall, kept App Data and Purge (Admin-only). Purge destroys App
// Data for good, so a request to Purge must name the App, as the Admin
// typed it to confirm.
func (s *server) routesUninstall(mux *http.ServeMux) {
	mux.HandleFunc("DELETE "+Prefix+"/apps/{id}", s.adminOnly(s.uninstallApp))
	mux.HandleFunc("GET "+Prefix+"/kept-data", s.adminOnly(s.listKeptData))
	mux.HandleFunc("POST "+Prefix+"/kept-data/{id}/purge", s.adminOnly(s.purgeKeptData))
}

type keptDataJSON struct {
	AppID         string     `json:"appId"`
	Name          string     `json:"name"`
	UninstalledAt *time.Time `json:"uninstalledAt"`
	// Bytes is null when the size could not be measured.
	Bytes *int64 `json:"bytes"`
}

// uninstallApp Uninstalls an App and keeps its App Data, or Purges it too
// with {"purge": true, "confirm": "<the App's name>"}.
func (s *server) uninstallApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Purge   bool   `json:"purge"`
		Confirm string `json:"confirm"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.Purge {
		name, err := s.installedName(r, id)
		if err != nil {
			s.runningError(w, r, err)
			return
		}
		if !confirmed(w, in.Confirm, name) {
			return
		}
	}
	err := s.Lifecycle.Uninstall(r.Context(), id, in.Purge)
	var purgeFailed *lifecycle.PurgeFailedError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.As(err, &purgeFailed):
		s.logError("purge at Uninstall failed", id, err)
		writeError(w, http.StatusBadGateway, "purge_failed", err.Error())
	case errors.Is(err, lifecycle.ErrUninstallIncomplete):
		s.logError("Uninstall incomplete", id, err)
		msg := "the App was Uninstalled and its data kept, but removing it fully failed; the Hub finishes when it next starts"
		if in.Purge {
			msg += ". Its data was not Purged: Purge it from the kept data list"
		}
		writeError(w, http.StatusBadGateway, "uninstall_incomplete", msg)
	default:
		s.runningError(w, r, err)
	}
}

func (s *server) listKeptData(w http.ResponseWriter, r *http.Request) {
	kept, err := s.Lifecycle.KeptData(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]keptDataJSON, 0, len(kept))
	for _, k := range kept {
		j := keptDataJSON{AppID: k.AppID, Name: k.Name}
		if k.Bytes >= 0 {
			j.Bytes = &k.Bytes
		}
		if !k.UninstalledAt.IsZero() {
			j.UninstalledAt = &k.UninstalledAt
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"keptData": out})
}

// purgeKeptData Purges the App Data an Uninstalled App kept:
// {"confirm": "<the App's name>"}.
func (s *server) purgeKeptData(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	kept, err := s.Lifecycle.KeptData(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	name := ""
	for _, k := range kept {
		if k.AppID == id {
			name = k.Name
			break
		}
	}
	switch {
	case name == "":
		// Nothing kept, or the App is installed: say which, and never
		// Purge what the Admin did not confirm.
		if _, ierr := s.installedName(r, id); ierr == nil {
			err = lifecycle.ErrInstalled
		} else {
			err = lifecycle.ErrNoKeptData
		}
	case !confirmed(w, in.Confirm, name):
		return
	default:
		err = s.Lifecycle.Purge(r.Context(), id)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, lifecycle.ErrInstalled):
		writeError(w, http.StatusConflict, "installed", "the App is installed: Uninstall it to Purge its App Data")
	case errors.Is(err, lifecycle.ErrNoKeptData):
		writeError(w, http.StatusNotFound, "no_kept_data", "no App Data is kept for this App")
	default:
		s.logError("purge failed", id, err)
		writeError(w, http.StatusBadGateway, "purge_failed", "Purging failed; what is left is still listed and can be Purged again: "+err.Error())
	}
}

// installedName returns the installed App's name, or
// lifecycle.ErrNotInstalled.
func (s *server) installedName(r *http.Request, id string) (string, error) {
	apps, err := s.Lifecycle.List(r.Context())
	if err != nil {
		return "", err
	}
	for _, a := range apps {
		if a.ID == id {
			return a.Name, nil
		}
	}
	return "", lifecycle.ErrNotInstalled
}

// confirmed checks the Admin typed the App's name to confirm a Purge, and
// answers 422 when not.
func confirmed(w http.ResponseWriter, typed, name string) bool {
	if typed == name {
		return true
	}
	writeError(w, http.StatusUnprocessableEntity, "confirmation_needed",
		"Purge destroys the App's data for good: confirm by typing the App's name, "+name)
	return false
}

func (s *server) logError(msg, appID string, err error) {
	if s.Log != nil {
		s.Log.Error(msg, "app", appID, "err", err)
	}
}
