package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/notices"
)

// User Deletion (Admin-only): delete a User, undo it within the undo
// window, and see which Apps have confirmed each deletion.
func (s *server) routesUserDeletion(mux *http.ServeMux) {
	mux.HandleFunc("DELETE "+Prefix+"/users/{username}", s.adminOnly(s.deleteUser))
	mux.HandleFunc("GET "+Prefix+"/user-deletions", s.adminOnly(s.listUserDeletions))
	mux.HandleFunc("POST "+Prefix+"/user-deletions/{id}/undo", s.adminOnly(s.undoUserDeletion))
}

// userDeletionJSON is one User Deletion. Username is null once the User
// is erased; Apps lists every App sent its notice, from then on.
type userDeletionJSON struct {
	ID        string          `json:"id"`
	Username  *string         `json:"username"`
	DeletedBy string          `json:"deletedBy"`
	DeletedAt time.Time       `json:"deletedAt"`
	EraseAt   time.Time       `json:"eraseAt"`
	ErasedAt  *time.Time      `json:"erasedAt"`
	CanUndo   bool            `json:"canUndo"`
	Complete  bool            `json:"complete"`
	Apps      []appNoticeJSON `json:"apps"`
}

type appNoticeJSON struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Installed   bool       `json:"installed"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"lastError,omitempty"`
	NextAttempt *time.Time `json:"nextAttemptAt,omitempty"`
	ConfirmedAt *time.Time `json:"confirmedAt"`
}

func toUserDeletionJSON(d identity.Deletion, apps []notices.AppNotice, now time.Time) userDeletionJSON {
	out := userDeletionJSON{
		ID: strconv.FormatInt(d.UserID, 10), DeletedBy: d.DeletedBy, DeletedAt: d.DeletedAt,
		EraseAt: d.EraseAt, ErasedAt: d.ErasedAt, Apps: []appNoticeJSON{},
		CanUndo: d.ErasedAt == nil && now.Before(d.EraseAt),
	}
	if d.Username != "" {
		out.Username = &d.Username
	}
	out.Complete = d.ErasedAt != nil
	for _, a := range apps {
		j := appNoticeJSON{ID: a.AppID, Name: a.AppName, Installed: a.Installed, Attempts: a.Attempts,
			LastError: a.LastError, ConfirmedAt: a.ConfirmedAt}
		if a.ConfirmedAt == nil {
			out.Complete = false
			if a.Installed {
				next := a.NextAttempt
				j.NextAttempt = &next
			}
		}
		out.Apps = append(out.Apps, j)
	}
	return out
}

// deleteUser starts a User Deletion: the User is signed out everywhere
// now, and erased once the undo window ends.
func (s *server) deleteUser(w http.ResponseWriter, r *http.Request) {
	grace := s.UserDeletionGrace
	if grace <= 0 {
		grace = identity.UserDeletionGrace
	}
	d, err := s.Identity.DeleteUser(r.Context(), currentUser(r), r.PathValue("username"), grace)
	switch {
	case errors.Is(err, identity.ErrDeleteSelf):
		writeError(w, http.StatusConflict, "delete_self", err.Error())
		return
	case err != nil:
		s.identityError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toUserDeletionJSON(d, nil, time.Now()))
}

func (s *server) listUserDeletions(w http.ResponseWriter, r *http.Request) {
	deletions, err := s.Identity.Deletions(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var status map[int64][]notices.AppNotice
	if s.Notices != nil {
		if status, err = s.Notices.Status(r.Context()); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	now := time.Now()
	out := make([]userDeletionJSON, len(deletions))
	for i, d := range deletions {
		out[i] = toUserDeletionJSON(d, status[d.UserID], now)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deletions": out})
}

// undoUserDeletion brings a deleted User back on the Hub, within the undo
// window.
func (s *server) undoUserDeletion(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such User Deletion")
		return
	}
	u, err := s.Identity.UndoDeletion(r.Context(), id)
	switch {
	case errors.Is(err, identity.ErrUndoTooLate):
		writeError(w, http.StatusConflict, "too_late", err.Error())
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such User Deletion")
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, toUserInfoJSON(u))
	}
}
