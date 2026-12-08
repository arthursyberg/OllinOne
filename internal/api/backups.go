package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/backup"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
)

// Backups and the Recovery Kit's backup key (Admin-only).
func (s *server) routesBackups(mux *http.ServeMux) {
	if s.Backup == nil {
		return
	}
	mux.HandleFunc("GET "+Prefix+"/backups", s.adminOnly(s.listBackups))
	mux.HandleFunc("POST "+Prefix+"/backups", s.adminOnly(s.takeBackup))
	mux.HandleFunc("POST "+Prefix+"/backups/{id}/restore", s.adminOnly(s.restoreBackup))
	mux.HandleFunc("GET "+Prefix+"/backups/destinations", s.adminOnly(s.listDestinations))
	mux.HandleFunc("PUT "+Prefix+"/backups/destinations/{name}", s.adminOnly(s.setDestination))
	mux.HandleFunc("DELETE "+Prefix+"/backups/destinations/{name}", s.adminOnly(s.removeDestination))
	mux.HandleFunc("POST "+Prefix+"/backups/test-restore", s.adminOnly(s.testRestore))
	mux.HandleFunc("GET "+Prefix+"/recovery-kit", s.adminOnly(s.getRecoveryKit))
	mux.HandleFunc("POST "+Prefix+"/recovery-kit/saved", s.adminOnly(s.recoveryKitSaved))
}

type backupJSON struct {
	ID      string    `json:"id"`
	TakenAt time.Time `json:"takenAt"`
	Kind    string    `json:"kind"`
	Apps    []string  `json:"apps"`
}

func toBackupJSON(b backup.Snapshot) backupJSON {
	apps := b.Apps
	if apps == nil {
		apps = []string{}
	}
	return backupJSON{ID: b.ID, TakenAt: b.TakenAt, Kind: b.Kind, Apps: apps}
}

// listBackups answers the backups on the Hub's disk, newest first, and
// how backing up has gone.
func (s *server) listBackups(w http.ResponseWriter, r *http.Request) {
	snaps, err := s.Backup.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st, err := s.Backup.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]backupJSON, 0, len(snaps))
	for _, b := range snaps {
		out = append(out, toBackupJSON(b))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"backups":       out,
		"lastSuccessAt": st.LastSuccessAt,
		"lastFailureAt": st.LastFailureAt,
		"lastError":     st.LastError,
	})
}

// takeBackup backs everything up now and answers the new backup.
func (s *server) takeBackup(w http.ResponseWriter, r *http.Request) {
	snap, err := s.Backup.Take(r.Context(), backup.OnDemand)
	if err != nil {
		// The Alerts list shows it too. The message is for the Admin: it
		// names what failed, not a secret.
		writeError(w, http.StatusBadGateway, "backup_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": toBackupJSON(snap)})
}

// restoreBackup restores one App to a backup: {"app": "<App id>"}.
func (s *server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		App string `json:"app"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.Backup.Restore(r.Context(), r.PathValue("id"), in.App)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, backup.ErrNoBackup):
		writeError(w, http.StatusNotFound, "no_backup", "there is no backup with this id")
	case errors.Is(err, backup.ErrAppNotInBackup):
		writeError(w, http.StatusUnprocessableEntity, "app_not_in_backup", "this backup holds no data of that App")
	case errors.Is(err, backup.ErrNoAppData):
		writeError(w, http.StatusConflict, "no_app_data",
			"the Hub has no data of this App to restore into: install it first, then restore")
	case errors.As(err, new(*provisioner.DataTooNewError)):
		writeError(w, http.StatusConflict, "data_too_new",
			"this backup holds data from a newer version of the App than the one installed, which cannot read it: "+err.Error())
	case errors.Is(err, lifecycle.ErrInstalling):
		writeError(w, http.StatusConflict, "installing", "the App is being installed; restore it once that finishes")
	default:
		s.logError("restore failed", in.App, err)
		writeError(w, http.StatusBadGateway, "restore_failed", err.Error())
	}
}

type destinationJSON struct {
	Name string `json:"name"`
	backup.DestinationSettings
	Description string `json:"description"`
	// HasSecret says a password or secret key is kept; it is never shown.
	HasSecret     bool       `json:"hasSecret"`
	AddedAt       *time.Time `json:"addedAt"`
	LastSuccessAt *time.Time `json:"lastSuccessAt"`
	LastFailureAt *time.Time `json:"lastFailureAt"`
	LastError     string     `json:"lastError"`
	LastTestAt    *time.Time `json:"lastTestAt"`
	LastTestApp   string     `json:"lastTestApp"`
	LastTestError string     `json:"lastTestError"`
}

// listDestinations answers where backups go (the Hub's disk first) and how
// backing up to each, and test-restoring from it, went. Secrets are left
// out.
func (s *server) listDestinations(w http.ResponseWriter, r *http.Request) {
	ds, err := s.Backup.Destinations(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]destinationJSON, 0, len(ds))
	for _, d := range ds {
		out = append(out, destinationJSON{Name: d.Name, DestinationSettings: d.Settings, Description: d.Settings.Describe(),
			HasSecret: d.HasSecret, AddedAt: d.AddedAt,
			LastSuccessAt: d.Status.LastSuccessAt, LastFailureAt: d.Status.LastFailureAt, LastError: d.Status.LastError,
			LastTestAt: d.Status.LastTestAt, LastTestApp: d.Status.LastTestApp, LastTestError: d.Status.LastTestError})
	}
	writeJSON(w, http.StatusOK, map[string]any{"destinations": out, "filesystems": backup.Filesystems})
}

// setDestination tests a destination and saves it if it works: name is
// "external" (kind folder, drive, nfs or smb) or "bucket" (kind s3). The
// SMB password goes in "password" and the bucket's secret key in
// "secretAccessKey"; left empty, the saved one is kept.
func (s *server) setDestination(w http.ResponseWriter, r *http.Request) {
	var in struct {
		backup.DestinationSettings
		Password        string `json:"password"`
		SecretAccessKey string `json:"secretAccessKey"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	secret := in.Password
	if in.Kind == backup.KindS3 {
		secret = in.SecretAccessKey
	}
	err := s.Backup.SetDestination(r.Context(), r.PathValue("name"), in.DestinationSettings, secret)
	var bad *backup.InvalidDestinationError
	var failed *backup.DestinationTestError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, backup.ErrNoDestination):
		writeError(w, http.StatusNotFound, "no_destination", "backups can go to \"external\" (a drive or share) and \"bucket\"")
	case errors.As(err, &bad):
		writeError(w, http.StatusUnprocessableEntity, "invalid_destination", bad.Reason)
	case errors.As(err, &failed):
		// Not saved. The message is for the Admin: what restic said.
		writeError(w, http.StatusUnprocessableEntity, "destination_test_failed", failed.Error())
	default:
		s.internalError(w, r, err)
	}
}

// removeDestination stops backing up to a destination; its backups stay
// where they are.
func (s *server) removeDestination(w http.ResponseWriter, r *http.Request) {
	err := s.Backup.RemoveDestination(r.Context(), r.PathValue("name"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, backup.ErrNoDestination):
		writeError(w, http.StatusNotFound, "no_destination", "no such backup destination was added")
	default:
		s.internalError(w, r, err)
	}
}

// testRestore checks every destination and test-restores a sampled App
// from each now, as the weekly test does, and answers how each went.
func (s *server) testRestore(w http.ResponseWriter, r *http.Request) {
	results, err := s.Backup.TestRestore(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type resultJSON struct {
		Destination string `json:"destination"`
		App         string `json:"app"`
		OK          bool   `json:"ok"`
		Error       string `json:"error,omitempty"`
	}
	out := make([]resultJSON, 0, len(results))
	for _, x := range results {
		res := resultJSON{Destination: x.Destination, App: x.App, OK: x.Err == nil}
		if x.Err != nil {
			res.Error = x.Err.Error()
		}
		out = append(out, res)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

// getRecoveryKit answers whether the Recovery Kit needs updating: until an
// Admin confirms saving the backup encryption key, it answers that key, so
// it can be saved.
func (s *server) getRecoveryKit(w http.ResponseWriter, r *http.Request) {
	saved, err := s.Backup.KeySaved(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := map[string]any{"backupKeySaved": saved}
	if !saved {
		// Only the part of the Kit that is new; the rest was shown once,
		// at setup.
		out["backupKey"] = s.Backup.Key()
	}
	writeJSON(w, http.StatusOK, out)
}

// recoveryKitSaved records that an Admin saved the backup key, which they
// type back: {"backupKey": "..."}.
func (s *server) recoveryKitSaved(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BackupKey string `json:"backupKey"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.Backup.ConfirmKeySaved(r.Context(), in.BackupKey)
	if errors.Is(err, backup.ErrWrongKey) {
		writeError(w, http.StatusUnprocessableEntity, "wrong_backup_key",
			"that is not the backup key: type it as your Recovery Kit shows it")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"backupKeySaved": true})
}
