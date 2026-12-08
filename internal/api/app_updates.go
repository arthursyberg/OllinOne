package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/appupdates"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// New versions of installed Apps, applied on an Admin's approval, and
// rolling one back (Admin-only).
func (s *server) routesAppUpdates(mux *http.ServeMux) {
	if s.AppUpdates == nil {
		return
	}
	mux.HandleFunc("GET "+Prefix+"/apps/updates", s.adminOnly(s.listAppUpdates))
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/update", s.adminOnly(s.updateApp))
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/rollback", s.adminOnly(s.rollBackApp))
}

// appUpdateJSON is a new version on offer for an installed App.
type appUpdateJSON struct {
	AppID string `json:"appId"`
	Name  string `json:"name"`
	// From is the version installed; Version, the one on offer.
	From    string `json:"from"`
	Version string `json:"version"`
	Changes string `json:"changes"`
	Source  string `json:"source"`
}

func toAppUpdateJSON(o appupdates.Offer) appUpdateJSON {
	return appUpdateJSON{AppID: o.AppID, Name: o.Name, From: o.From, Version: o.To, Changes: o.Changes, Source: string(o.Source)}
}

// rollbackJSON is what rolling an App back returns it to.
type rollbackJSON struct {
	Version   string    `json:"version"`
	Backup    string    `json:"backup"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func toRollbackJSON(p *appupdates.RollbackPoint) *rollbackJSON {
	if p == nil {
		return nil
	}
	return &rollbackJSON{Version: p.Version, Backup: p.BackupID, UpdatedAt: p.UpdatedAt}
}

// listAppUpdates answers the installed Apps whose Source lists a newer
// version, with what changed.
func (s *server) listAppUpdates(w http.ResponseWriter, r *http.Request) {
	offers, err := s.AppUpdates.Offers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]appUpdateJSON, 0, len(offers))
	for _, o := range offers {
		out = append(out, toAppUpdateJSON(o))
	}
	writeJSON(w, http.StatusOK, map[string]any{"updates": out})
}

// updateApp applies the version an Admin approved: {"version": "1.1.0"}.
// It answers once the App runs it, or once a failed update was rolled
// back.
func (s *server) updateApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	appID := r.PathValue("id")
	app, snap, err := s.AppUpdates.Update(r.Context(), appID, in.Version)
	var refused *appupdates.RefusedError
	var failed *appupdates.FailedError
	var badSettings *lifecycle.SettingsError
	var tooNew *provisioner.DataTooNewError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"app": toAppJSON(app), "backup": snap.ID})
	case errors.Is(err, lifecycle.ErrNotInstalled):
		writeError(w, http.StatusNotFound, "not_installed", "no installed App has this id")
	case errors.Is(err, appupdates.ErrNoUpdate):
		writeError(w, http.StatusConflict, "no_update", "the App's Source lists no newer version of it")
	case errors.Is(err, appupdates.ErrVersionChanged):
		writeError(w, http.StatusConflict, "version_changed",
			"the App's Source now offers another version than the one approved; look at the updates again")
	case errors.As(err, &refused):
		writeError(w, http.StatusUnprocessableEntity, "package_refused", err.Error())
	case errors.As(err, &tooNew):
		writeError(w, http.StatusConflict, "data_too_new", tooNew.Error())
	case errors.As(err, &badSettings):
		writeError(w, http.StatusUnprocessableEntity, "invalid_settings",
			"the new version needs a setting the App does not have:\n"+apppackage.FormatProblems(badSettings.Problems))
	case errors.Is(err, lifecycle.ErrAddressTaken):
		writeError(w, http.StatusConflict, "address_taken", "another installed App already has the new version's address")
	case errors.Is(err, provisioner.ErrUnsupported), errors.Is(err, provisioner.ErrFull):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_need", err.Error())
	case errors.As(err, &failed):
		s.logError("App update failed", appID, err)
		writeError(w, http.StatusBadGateway, "update_failed", err.Error())
	case errors.Is(err, sources.ErrNotListed):
		writeError(w, http.StatusConflict, "no_update", "the App's Source lists no newer version of it")
	default:
		s.logError("App update failed before changing anything", appID, err)
		writeError(w, http.StatusBadGateway, "update_not_applied", "nothing was changed: "+err.Error())
	}
}

// rollBackApp undoes the App's last update by restoring the backup taken
// just before it, and answers the App as it runs after.
func (s *server) rollBackApp(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	app, err := s.AppUpdates.Rollback(r.Context(), appID)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"app": toAppJSON(app)})
	case errors.Is(err, lifecycle.ErrNotInstalled):
		writeError(w, http.StatusNotFound, "not_installed", "no installed App has this id")
	case errors.Is(err, appupdates.ErrNoRollback):
		writeError(w, http.StatusConflict, "no_rollback", "the App has no update to roll back")
	default:
		s.logError("rollback failed", appID, err)
		writeError(w, http.StatusBadGateway, "rollback_failed", err.Error())
	}
}
