// Package api is the Hub's one versioned HTTP JSON API, under /api/v1/.
// The front end and the integration tests both use it, and every check
// (home network, signed in, Admin) is enforced here, on the server.
package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
	"github.com/arthursyberg/OllinOne/internal/appupdates"
	"github.com/arthursyberg/OllinOne/internal/backup"
	"github.com/arthursyberg/OllinOne/internal/homenet"
	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/notices"
	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/pairing"
	"github.com/arthursyberg/OllinOne/internal/restrictions"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/internal/sshkey"
	"github.com/arthursyberg/OllinOne/internal/trust"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
	"github.com/arthursyberg/OllinOne/internal/updates"
)

// Prefix is the path every API endpoint lives under.
const Prefix = "/api/v1"

// Deps are the Hub modules the API is a front for.
type Deps struct {
	// Web is the built front end, served for every non-API path.
	Web fs.FS
	// Trust serves the guide to trusting the Hub's root certificate under
	// /trust (see internal/trust). Caddy also routes it over plain HTTP.
	Trust    http.Handler
	Identity *identity.Service
	// Shop lists the Sources' App Packages; Lifecycle installs Apps.
	Shop      *sources.Shop
	Lifecycle *lifecycle.Lifecycle
	// OIDC is the Hub's OpenID Connect Provider, served under
	// oidcprovider.Path.
	OIDC *oidcprovider.Provider
	// Restrictions say who may open each App.
	Restrictions *restrictions.Restrictions
	// Pairing connects phones' Sister Apps to Apps.
	Pairing *pairing.Pairing
	// Notices delivers User Deletion notices to Apps; Admins see which
	// Apps have confirmed each. Nil shows none.
	Notices *notices.Notices
	// UserDeletionGrace is how long an Admin may undo a User Deletion;
	// zero means identity.UserDeletionGrace.
	UserDeletionGrace time.Duration
	// Alerts is the list of Hub problems Admins see.
	Alerts *alerts.Alerts
	// Backup takes and restores backups and holds the backup key for the
	// Recovery Kit. Nil leaves backups out of the API.
	Backup *backup.Backup
	// AppUpdates offers new versions of installed Apps and applies them
	// on approval. Nil leaves App updates out of the API.
	AppUpdates *appupdates.Updates
	// Home defines the home network; Proxies says whose X-Forwarded-For
	// to believe when telling where a request comes from.
	Home    *homenet.Policy
	Proxies homenet.Proxies
	// DiskRecoveryKeyFile is where the Core installer leaves the data
	// disk's recovery key. When the file exists, first-run setup adds the
	// key to the Recovery Kit.
	DiskRecoveryKeyFile string
	// Updates is the Core's update status.
	Updates updates.Reader
	// Tunnel is how every device reaches the Hub; first-run setup sets it
	// up first.
	Tunnel *tunnel.Service
	// SSHKey is the Repair Key that may log in to the Core over SSH; nil
	// leaves it out of the API.
	SSHKey *sshkey.Store
	// Restart ends the Hub so Docker starts it again, as a whole-Hub
	// restore needs. Nil means the Hub cannot restore a backup of a whole
	// Hub.
	Restart func()
	// Ready reports whether the Hub can serve: the health endpoint fails
	// until it returns nil, and the Core rolls back an update whose Hub
	// never gets there. Nil means always ready.
	Ready func(context.Context) error
	Log   *slog.Logger
}

// New returns the Hub's HTTP handler: the API plus the front end.
func New(d Deps) http.Handler {
	s := &server{Deps: d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Prefix+"/health", s.health)
	s.routesIdentity(mux)
	s.routesApps(mux)
	s.routesAppSignIn(mux)
	s.routesRestrictions(mux)
	s.routesPairing(mux)
	mux.Handle("GET "+trust.GuidePath, d.Trust)
	mux.Handle("GET "+trust.GuidePath+"/", d.Trust)
	s.routesAppUpdates(mux)
	s.routesRunning(mux)
	s.routesUpdates(mux)
	s.routesUninstall(mux)
	s.routesTunnel(mux)
	s.routesBackups(mux)
	s.routesUserDeletion(mux)
	s.routesSSHKey(mux)
	mux.Handle(Prefix+"/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such API endpoint")
	}))
	mux.Handle("/", frontEnd(d.Web))

	// The OIDC endpoints are called by Apps' servers and, for the token
	// endpoint, possibly by their pages from another origin: state, PKCE
	// and client secrets protect them, not the same-origin check.
	root := http.NewServeMux()
	if d.OIDC != nil {
		root.Handle(oidcprovider.Path+"/", d.OIDC)
	}
	root.Handle("/", sameOrigin(mux))
	return securityHeaders(s.coreDoor(root))
}

type server struct {
	Deps
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if s.Ready != nil {
		if err := s.Ready(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// writeJSON writes v as a JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError is the body of every error response:
// {"error": {"code": "...", "message": "..."}}. Clients branch on code.
type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	var e apiError
	e.Error.Code = code
	e.Error.Message = message
	writeJSON(w, status, e)
}

func (s *server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if s.Log != nil {
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	writeError(w, http.StatusInternalServerError, "internal", "something went wrong on the Hub")
}

// sameOrigin refuses state-changing requests sent by another site's page:
// browsers send Origin on those, and it must name the Hub itself. With the
// SameSite=Strict session cookie and JSON-only bodies this stops CSRF.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					writeError(w, http.StatusForbidden, "cross_origin", "cross-site request refused")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// frontEnd serves the built front end; unknown paths get index.html so the
// front end can route on the client. Files under assets/ carry a hash of
// their content in their name, so browsers may keep them for good.
func frontEnd(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			if _, err := fs.Stat(web, r.URL.Path[1:]); err == nil {
				if strings.HasPrefix(r.URL.Path, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				// Go knows no font types, and the Hub image has no
				// mime.types to look them up in.
				switch path.Ext(r.URL.Path) {
				case ".woff2":
					w.Header().Set("Content-Type", "font/woff2")
				case ".woff":
					w.Header().Set("Content-Type", "font/woff")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(web, "index.html")
		if err != nil {
			http.Error(w, "the Hub front end was not built into this binary", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
