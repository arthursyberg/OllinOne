package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/backup"
)

// canRestoreHub reports whether first-run setup can offer to restore a
// whole Hub from a backup.
func (s *server) canRestoreHub() bool { return s.Backup != nil && s.Restart != nil }

// restoreHub restores a whole Hub from a backup, in place of first-run
// setup: {"backupKey": "...", "backup": "<id, or empty for the latest>",
// and the destination the backups are at, as for setDestination}. Only a
// fresh Hub, with no Admin yet, takes it. It answers 202 with the backup
// it restores, then restarts the Hub, which restores it as it starts;
// GET /setup tells how the restore goes. The restored Hub keeps the Tunnel
// setup just verified, token and domain, in place of the backup's, and
// every App comes back at that domain's addresses.
func (s *server) restoreHub(w http.ResponseWriter, r *http.Request) {
	if !s.canRestoreHub() {
		writeError(w, http.StatusNotFound, "not_found", "this Hub cannot restore a backup")
		return
	}
	var in struct {
		backup.DestinationSettings
		Password        string `json:"password"`
		SecretAccessKey string `json:"secretAccessKey"`
		BackupKey       string `json:"backupKey"`
		Backup          string `json:"backup"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	open, err := s.Identity.SetupOpen(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !open {
		writeError(w, http.StatusConflict, "setup_completed", "this Hub is already set up; only a fresh Hub can be restored from a backup")
		return
	}
	keep, err := s.Tunnel.Settings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	secret := in.Password
	if in.Kind == backup.KindS3 {
		secret = in.SecretAccessKey
	}
	snap, err := s.Backup.StartHubRestore(r.Context(), in.DestinationSettings, secret, in.BackupKey, in.Backup, keep)
	var bad *backup.InvalidDestinationError
	var unreachable *backup.DestinationTestError
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"backup": toBackupJSON(snap)})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		s.Restart()
	case errors.Is(err, backup.ErrWrongKey):
		writeError(w, http.StatusUnprocessableEntity, "wrong_backup_key",
			"that backup key does not open the backups there: type it as your Recovery Kit shows it")
	case errors.As(err, &bad):
		writeError(w, http.StatusUnprocessableEntity, "invalid_destination", bad.Reason)
	case errors.As(err, &unreachable):
		writeError(w, http.StatusUnprocessableEntity, "destination_unreachable", unreachable.Error())
	case errors.Is(err, backup.ErrNoHubBackup):
		writeError(w, http.StatusNotFound, "no_backup", "there is no backup of a Hub there")
	case errors.Is(err, backup.ErrNoBackup):
		writeError(w, http.StatusNotFound, "no_backup", "there is no backup with this id there")
	case errors.Is(err, backup.ErrRestoring):
		writeError(w, http.StatusConflict, "restoring", "the Hub is already being restored from a backup")
	default:
		s.internalError(w, r, err)
	}
}
