package api

import (
	"errors"
	"net/http"

	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/sshkey"
)

// The SSH key for repairs: Admins read, replace and remove it in settings,
// and the first Admin may set or skip it once, as the last step of
// first-run setup (before they have a second factor).
func (s *server) routesSSHKey(mux *http.ServeMux) {
	if s.SSHKey == nil {
		return
	}
	mux.HandleFunc("GET "+Prefix+"/ssh-key", s.adminOnly(s.getSSHKey))
	mux.HandleFunc("PUT "+Prefix+"/ssh-key", s.adminOnly(s.putSSHKey))
	mux.HandleFunc("DELETE "+Prefix+"/ssh-key", s.adminOnly(s.deleteSSHKey))
	mux.HandleFunc("POST "+Prefix+"/setup/ssh-key", s.setupSSHStep(false))
	mux.HandleFunc("POST "+Prefix+"/setup/ssh-key/skip", s.setupSSHStep(true))
}

type sshKeyJSON struct {
	// Key is null when no key may log in.
	Key *sshkey.Key `json:"key"`
}

func (s *server) getSSHKey(w http.ResponseWriter, r *http.Request) {
	k, err := s.SSHKey.Current()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sshKeyJSON{Key: k})
}

func (s *server) putSSHKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	k, err := s.SSHKey.Set(in.Key)
	if err != nil {
		s.sshKeyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sshKeyJSON{Key: &k})
}

func (s *server) deleteSSHKey(w http.ResponseWriter, r *http.Request) {
	if err := s.SSHKey.Remove(); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setupSSHStep sets the key (or skips it) for the first Admin, signed in
// by finishing setup, while the step is open.
func (s *server) setupSSHStep(skip bool) http.HandlerFunc {
	return s.signedIn(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != identity.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin_only", "only Admins can do this")
			return
		}
		var in struct {
			Key string `json:"key"`
		}
		if !skip && !readJSON(w, r, &in) {
			return
		}
		k, err := s.SSHKey.TakeSetupStep(r.Context(), in.Key, skip)
		if err != nil {
			s.sshKeyError(w, r, err)
			return
		}
		if k == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, sshKeyJSON{Key: k})
	})
}

func (s *server) sshKeyError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *sshkey.InvalidKeyError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_ssh_key", invalid.Reason)
	case errors.Is(err, sshkey.ErrSetupStepTaken):
		writeError(w, http.StatusConflict, "ssh_key_step_taken", err.Error())
	default:
		s.internalError(w, r, err)
	}
}
