package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/updates"
)

// Updates of the Core and Hub, and the Alerts list (both Admin-only).
func (s *server) routesUpdates(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/updates", s.adminOnly(s.getUpdates))
	mux.HandleFunc("GET "+Prefix+"/alerts", s.adminOnly(s.listAlerts))
	mux.HandleFunc("DELETE "+Prefix+"/alerts/{id}", s.adminOnly(s.dismissAlert))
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

type alertJSON struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail"`
	RaisedAt time.Time `json:"raisedAt"`
}

func (s *server) listAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Alerts.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]alertJSON, len(list))
	for i, a := range list {
		out[i] = alertJSON{ID: a.ID, Kind: a.Kind, Title: a.Title, Detail: a.Detail, RaisedAt: a.RaisedAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
}

func (s *server) dismissAlert(w http.ResponseWriter, r *http.Request) {
	err := s.Alerts.Dismiss(r.Context(), r.PathValue("id"), currentUser(r).Username)
	if errors.Is(err, alerts.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no_such_alert", "there is no such alert")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
