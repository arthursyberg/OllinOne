package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/backup"
	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
)

// sessionCookie holds the session token. It is Secure (browsers reach the
// Hub only through the Tunnel, over HTTPS), HttpOnly, and SameSite=Strict.
const sessionCookie = "ollinone_session"

type userJSON struct {
	Username     string `json:"username"`
	Role         string `json:"role"`
	SecondFactor bool   `json:"secondFactor"`
}

type sessionJSON struct {
	User userJSON `json:"user"`
}

func toSessionJSON(u identity.User) sessionJSON {
	return sessionJSON{User: userJSON{Username: u.Username, Role: string(u.Role), SecondFactor: u.SecondFactor}}
}

func (s *server) routesIdentity(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/setup", s.getSetup)
	mux.HandleFunc("POST "+Prefix+"/setup", s.claimedOnly(s.startSetup))
	mux.HandleFunc("POST "+Prefix+"/setup/complete", s.claimedOnly(s.completeSetup))
	mux.HandleFunc("POST "+Prefix+"/setup/restore", s.claimedOnly(s.restoreHub))
	mux.HandleFunc("POST "+Prefix+"/session", s.signIn)
	mux.HandleFunc("GET "+Prefix+"/session", s.signedIn(s.getSession))
	mux.HandleFunc("DELETE "+Prefix+"/session", s.signOut)
	s.routesUsers(mux)
	s.routesMe(mux)
}

type userKey struct{}

// signedIn refuses requests without a valid session and passes the User on
// in the request context (see currentUser).
func (s *server) signedIn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not_signed_in", "sign in first")
			return
		}
		u, err := s.Identity.SessionUser(r.Context(), c.Value)
		if errors.Is(err, identity.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, "not_signed_in", "sign in first")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}

// adminOnly refuses requests from anyone but a signed-in Admin with
// two-factor sign-in on. Every Admin-only endpoint is wrapped in it, so
// the check holds on the server whatever the front end shows.
func (s *server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.signedIn(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u.Role != identity.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin_only", "only Admins can do this")
			return
		}
		if !u.SecondFactor {
			writeError(w, http.StatusForbidden, "second_factor_required",
				"Admins must turn on two-factor sign-in before using Admin screens")
			return
		}
		next(w, r)
	})
}

// currentUser is the signed-in User of a request wrapped by signedIn.
func currentUser(r *http.Request) identity.User {
	u, _ := r.Context().Value(userKey{}).(identity.User)
	return u
}

// getSetup tells where first-run setup stands (see setupStep), and what
// the browser asking needs for its step: the routes to add once the
// domain is typed, and whether it holds the setup claim.
func (s *server) getSetup(w http.ResponseWriter, r *http.Request) {
	step, st, err := s.setupStep(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	claimed, err := s.claimed(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	door := s.door(r)
	out := map[string]any{
		"step":        step,
		"open":        step != stepDone,
		"door":        door,
		"homeNetwork": s.Home.FromHome(r, s.Proxies),
		"claimed":     claimed && door == router.DoorTunnel,
		"connected":   st.Connected,
	}
	// Outside the home network the Core's address tells nothing of the
	// Tunnel being set up.
	private := door == router.DoorCore && !s.Home.FromHome(r, s.Proxies)
	if st.Domain != "" && !private {
		out["domain"] = st.Domain
		out["hubUrl"] = tunnel.HubURL(st.Domain)
		out["routes"] = tunnelRoutes(st.Domain)
	}
	// The optional last step: the first Admin may paste an SSH key.
	if s.SSHKey != nil {
		step, err := s.SSHKey.SetupStepOpen(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out["sshKeyStep"] = step
	}
	if s.canRestoreHub() {
		out["canRestore"] = true
		out["filesystems"] = backup.Filesystems
		st, err := s.Backup.HubRestoreStatus()
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if st != nil {
			out["restore"] = st
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *server) startSetup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	if s.Backup != nil && s.Backup.HubRestorePending() {
		writeError(w, http.StatusConflict, "restoring", "the Hub is being restored from a backup")
		return
	}
	p, err := s.Identity.StartSetup(r.Context(), in.Username, in.Password)
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	kit := map[string]string{"recoveryCode": p.RecoveryKit.RecoveryCode}
	if key := s.diskRecoveryKey(r); key != "" {
		kit["diskRecoveryKey"] = key
	}
	if s.Backup != nil {
		kit["backupKey"] = s.Backup.Key()
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"setupToken":  p.Token,
		"recoveryKit": kit,
	})
}

// diskRecoveryKey is the data disk's recovery key the Core installer left
// for the Recovery Kit, or "" when there is none (no encrypted disk, or the
// Hub is not running on a Core).
func (s *server) diskRecoveryKey(r *http.Request) string {
	if s.DiskRecoveryKeyFile == "" {
		return ""
	}
	b, err := os.ReadFile(s.DiskRecoveryKeyFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && s.Log != nil {
			s.Log.Error("reading the disk recovery key", "path", s.DiskRecoveryKeyFile, "err", err)
		}
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *server) completeSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupToken   string `json:"setupToken"`
		RecoveryCode string `json:"recoveryCode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	session, err := s.Identity.CompleteSetup(r.Context(), in.SetupToken, in.RecoveryCode, r.UserAgent())
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	// The Admin confirmed saving the whole Kit, backup key included.
	if s.Backup != nil {
		if err := s.Backup.MarkKeySaved(r.Context()); err != nil && s.Log != nil {
			s.Log.Error("recording the saved backup key", "err", err)
		}
	}
	setSessionCookie(w, session)
	writeJSON(w, http.StatusOK, toSessionJSON(session.User))
}

// signIn takes a username and password, plus "code" from the
// authenticator app once the User has a second factor. An Admin who lost
// their second factor sends the Recovery Kit's code as "recoveryCode"
// instead; the answer then holds the replacement code in "recoveryKit".
func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		credentials
		Code         string `json:"code"`
		RecoveryCode string `json:"recoveryCode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	signed, err := s.Identity.SignIn(r.Context(), identity.Credentials{
		Username:     in.Username,
		Password:     in.Password,
		Code:         in.Code,
		RecoveryCode: in.RecoveryCode,
		UserAgent:    r.UserAgent(),
	})
	if err != nil {
		s.identityError(w, r, err)
		return
	}
	setSessionCookie(w, signed.Session)
	out := struct {
		sessionJSON
		RecoveryKit *recoveryKitJSON `json:"recoveryKit,omitempty"`
	}{sessionJSON: toSessionJSON(signed.User)}
	if signed.NewRecoveryCode != "" {
		out.RecoveryKit = &recoveryKitJSON{RecoveryCode: signed.NewRecoveryCode}
	}
	writeJSON(w, http.StatusOK, out)
}

type recoveryKitJSON struct {
	RecoveryCode string `json:"recoveryCode"`
}

func (s *server) getSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, toSessionJSON(currentUser(r)))
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.Identity.SignOut(r.Context(), c.Value); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func setSessionCookie(w http.ResponseWriter, session identity.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    session.Token,
		Path:     "/",
		Expires:  session.Expires,
		MaxAge:   int(time.Until(session.Expires).Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *server) identityError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *identity.InvalidError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusUnprocessableEntity, invalid.Code, invalid.Message)
	case errors.Is(err, identity.ErrSetupCompleted):
		writeError(w, http.StatusConflict, "setup_completed", err.Error())
	case errors.Is(err, identity.ErrSetupNotStarted):
		writeError(w, http.StatusConflict, "setup_not_started", err.Error())
	case errors.Is(err, identity.ErrRecoveryKitNotConfirmed):
		writeError(w, http.StatusUnprocessableEntity, "recovery_kit_not_confirmed",
			"type the recovery code from your Recovery Kit to confirm you saved it")
	case errors.Is(err, identity.ErrBadCredentials):
		writeError(w, http.StatusUnauthorized, "bad_credentials", err.Error())
	case errors.Is(err, identity.ErrSecondFactorRequired):
		writeError(w, http.StatusUnauthorized, "second_factor_required", err.Error())
	case errors.Is(err, identity.ErrBadSecondFactor):
		writeError(w, http.StatusUnauthorized, "bad_second_factor", err.Error())
	case errors.Is(err, identity.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", err.Error())
	case errors.Is(err, identity.ErrNoEnrollment):
		writeError(w, http.StatusConflict, "no_enrollment", err.Error())
	case errors.Is(err, identity.ErrSecondFactorRequiredForAdmins):
		writeError(w, http.StatusConflict, "second_factor_required_for_admins", err.Error())
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such User, invite or session")
	case errors.Is(err, identity.ErrInviteInvalid):
		writeError(w, http.StatusGone, "invite_invalid", err.Error())
	case errors.Is(err, identity.ErrResetInvalid):
		writeError(w, http.StatusGone, "reset_invalid", err.Error())
	case errors.Is(err, identity.ErrUsernameTaken):
		writeError(w, http.StatusConflict, "username_taken", err.Error())
	case errors.Is(err, identity.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// readJSON decodes a JSON request body into v, answering 400 on failure.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "the request body is not valid JSON")
		return false
	}
	return true
}
