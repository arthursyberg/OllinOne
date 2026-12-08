package api

import (
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/updates"
)

// Updates of the Core and Hub (Admin-only). Rolled-back updates show in the
// Alerts list, raised by updates.Watcher.
func (s *server) routesUpdates(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/updates", s.adminOnly(s.getUpdates))
}

type updatesJSON struct {
	// Release is the running OllinOne Release; null until the Core first
	// updates (it runs what it was installed with).
	Release    *string          `json:"release"`
	CheckedAt  *time.Time       `json:"checkedAt"`
	CheckError string           `json:"checkError,omitempty"`
	History    []updates.Update `json:"history"`
}

func (s *server) getUpdates(w http.ResponseWriter, r *http.Request) {
	st, err := s.Updates.Status()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := updatesJSON{CheckError: st.CheckError, History: st.History}
	if st.Release != "" {
		out.Release = &st.Release
	}
	if !st.CheckedAt.IsZero() {
		out.CheckedAt = &st.CheckedAt
	}
	writeJSON(w, http.StatusOK, out)
}
