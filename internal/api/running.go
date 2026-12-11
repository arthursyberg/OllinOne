package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/arthursyberg/OllinOne/internal/lifecycle"
)

// Running Apps day to day and the Alerts list (Admin-only).
func (s *server) routesRunning(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/apps/{id}", s.adminOnly(s.appStatus))
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/stop", s.adminOnly(s.appAction(s.Lifecycle.Stop)))
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/start", s.adminOnly(s.appAction(s.Lifecycle.Start)))
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/restart", s.adminOnly(s.appAction(s.Lifecycle.Restart)))
	mux.HandleFunc("GET "+Prefix+"/apps/{id}/logs", s.adminOnly(s.appLogs))
	mux.HandleFunc("GET "+Prefix+"/alerts", s.adminOnly(s.listAlerts))
}

type appStatusJSON struct {
	appJSON
	State        string `json:"state"`
	Health       string `json:"health"`
	HealthDetail string `json:"healthDetail,omitempty"`
	Restarts     int    `json:"restarts"`
	DataBytes    int64  `json:"dataBytes"`
	// Update is a newer version on offer, or null; Rollback is what
	// rolling the App's last update back returns it to, or null.
	Update   *appUpdateJSON `json:"update"`
	Rollback *rollbackJSON  `json:"rollback"`
}

// appStatus answers an installed App's running and health state, checked
// now, and the size of its App Data.
func (s *server) appStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Lifecycle.Status(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runningError(w, r, err)
		return
	}
	out := appStatusJSON{
		appJSON: s.toAppJSON(st.App), State: string(st.State), Health: string(st.Health),
		HealthDetail: st.HealthDetail, Restarts: st.Restarts, DataBytes: st.DataBytes,
	}
	if s.AppUpdates != nil {
		// A Source that cannot be read hides the offer, not the status.
		offer, err := s.AppUpdates.OfferFor(r.Context(), st.ID)
		if err != nil {
			s.logError("looking for a new version", st.ID, err)
		} else if offer != nil {
			u := toAppUpdateJSON(*offer)
			out.Update = &u
		}
		point, err := s.AppUpdates.RollbackPoint(r.Context(), st.ID)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.Rollback = toRollbackJSON(point)
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": out})
}

// appAction runs stop, start or restart, then answers the App's status.
func (s *server) appAction(action func(ctx context.Context, appID string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := action(r.Context(), r.PathValue("id")); err != nil {
			s.runningError(w, r, err)
			return
		}
		s.appStatus(w, r)
	}
}

type logLineJSON struct {
	Container string    `json:"container"`
	Stream    string    `json:"stream"`
	Time      time.Time `json:"time"`
	Text      string    `json:"text"`
}

// appLogs answers the last lines an App's containers wrote, oldest first:
// ?tail=N lines (default 200).
func (s *server) appLogs(w http.ResponseWriter, r *http.Request) {
	tail := 200
	if v := r.URL.Query().Get("tail"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > lifecycle.MaxLogLines {
			writeError(w, http.StatusBadRequest, "bad_request",
				"tail must be a number of lines from 1 to "+strconv.Itoa(lifecycle.MaxLogLines))
			return
		}
		tail = n
	}
	lines, err := s.Lifecycle.Logs(r.Context(), r.PathValue("id"), tail)
	if err != nil {
		s.runningError(w, r, err)
		return
	}
	out := make([]logLineJSON, 0, len(lines))
	for _, l := range lines {
		out = append(out, logLineJSON{Container: l.Container, Stream: l.Stream, Time: l.Time, Text: l.Text})
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out})
}

func (s *server) runningError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, lifecycle.ErrNotInstalled) {
		writeError(w, http.StatusNotFound, "not_installed", "no installed App has this id")
		return
	}
	s.internalError(w, r, err)
}

type alertJSON struct {
	Kind      string    `json:"kind"`
	Subject   string    `json:"subject"`
	Message   string    `json:"message"`
	RaisedAt  time.Time `json:"raisedAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *server) listAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Alerts.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]alertJSON, 0, len(list))
	for _, a := range list {
		out = append(out, alertJSON{Kind: string(a.Kind), Subject: a.Subject, Message: a.Message,
			RaisedAt: a.RaisedAt, UpdatedAt: a.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
}
