package api

import (
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/arthursyberg/OllinOne/internal/lifecycle"
	"github.com/arthursyberg/OllinOne/internal/pairing"
	"github.com/arthursyberg/OllinOne/internal/provisioner"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func (s *server) routesApps(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/shop", s.adminOnly(s.getShop))
	mux.HandleFunc("POST "+Prefix+"/shop/refresh", s.adminOnly(s.refreshShop))
	mux.HandleFunc("GET "+Prefix+"/shop/{id}", s.adminOnly(s.getShopApp))
	mux.HandleFunc("GET "+Prefix+"/shop/{id}/files/{name...}", s.adminOnly(s.getShopFile))
	mux.HandleFunc("GET "+Prefix+"/apps", s.signedIn(s.listApps))
	mux.HandleFunc("GET "+Prefix+"/apps/{id}/icon", s.signedIn(s.getAppIcon))
	mux.HandleFunc("POST "+Prefix+"/apps", s.adminOnly(s.installApp))
}

type shopAppJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Category    string `json:"category"`
	License     string `json:"license"`
	Author      string `json:"author"`
	Source      string `json:"source"`
	// Unreviewed marks an App from the Community Source, which the
	// OllinOne team has not reviewed.
	Unreviewed bool `json:"unreviewed"`
	// Icon and Screenshots are the Hub's addresses for the package's
	// images.
	Icon        string    `json:"icon"`
	Screenshots []string  `json:"screenshots"`
	Needs       needsJSON `json:"needs"`
	// SisterApp is set when the App has a phone app, connected by Pairing.
	SisterApp *sisterAppJSON `json:"sisterApp"`
	Installed bool           `json:"installed"`
	// KeptData says installing it picks up App Data it kept when it was
	// Uninstalled.
	KeptData bool          `json:"keptData"`
	Settings []settingJSON `json:"settings"`
}

// needsJSON is what an App needs from the Hub: its App Data.
type needsJSON struct {
	Databases []databaseJSON `json:"databases"`
	Storage   []string       `json:"storage"`
	Secrets   []string       `json:"secrets"`
}

type databaseJSON struct {
	Name   string `json:"name"`
	Engine string `json:"engine"`
}

type sisterAppJSON struct {
	AppStore  string `json:"appStore,omitempty"`
	PlayStore string `json:"playStore,omitempty"`
}

// settingJSON is a setting the install screen asks the Admin for.
type settingJSON struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required"`
}

type appJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source"`
	URL     string `json:"url"`
	// SisterApp is the App's phone app, or null: an App with one offers
	// "Connect phone".
	SisterApp *apppackage.SisterApp `json:"sisterApp"`
	// Pairing is what "Connect phone" shows, or null for an App without a
	// Sister App.
	Pairing *pairingJSON `json:"pairing"`
	// Icon is the Hub's address for the App's icon, for the launcher. It
	// answers 404 when the App's Source no longer lists an icon for it.
	Icon string `json:"icon"`
}

// pairingJSON tells a phone which Hub and which App to connect to: URI is
// the QR code's text, Hub the Hub's address for a User to type instead.
// Neither is secret, and both last as long as the Hub keeps its domain.
type pairingJSON struct {
	Hub string `json:"hub"`
	URI string `json:"uri"`
}

func (s *server) toAppJSON(a lifecycle.App) appJSON {
	out := appJSON{
		ID: a.ID, Name: a.Name, Version: a.Version, Source: string(a.Source), URL: a.URL, SisterApp: a.SisterApp,
		Icon: Prefix + "/apps/" + url.PathEscape(a.ID) + "/icon",
	}
	if a.SisterApp != nil {
		hub := s.OIDC.HubURL()
		out.Pairing = &pairingJSON{Hub: hub, URI: pairing.URI(hub, a.ID)}
	}
	return out
}

// getShop lists the Apps the Sources offer, narrowed by the query
// parameters q (part of the name), category and source, with every
// category there is to filter by.
func (s *server) getShop(w http.ResponseWriter, r *http.Request) {
	listings, err := s.Shop.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	q := r.URL.Query()
	shown := sources.Filter(listings, sources.Query{
		Text:     q.Get("q"),
		Category: q.Get("category"),
		Source:   sources.Name(q.Get("source")),
	})
	out, ok := s.shopApps(w, r, shown)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out, "categories": sources.Categories(listings)})
}

// getShopApp is an App's page in the Shop.
func (s *server) getShopApp(w http.ResponseWriter, r *http.Request) {
	listing, err := s.Shop.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, sources.ErrNotListed) {
		writeError(w, http.StatusNotFound, "not_in_shop", "no Source lists an App with this id")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out, ok := s.shopApps(w, r, []sources.Listing{listing})
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": out[0]})
}

// getShopFile serves a listed App's icon or one of its screenshots.
func (s *server) getShopFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	b, err := s.Shop.File(r.Context(), r.PathValue("id"), name)
	switch {
	case errors.Is(err, sources.ErrNotListed):
		writeError(w, http.StatusNotFound, "not_in_shop", "no Source lists an App with this id")
		return
	case errors.Is(err, sources.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "no_such_file", "the App Package names no such icon or screenshot")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", imageType(name))
	w.Header().Set("Cache-Control", "private, max-age=300")
	// An SVG icon must never run as a document.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	_, _ = w.Write(b)
}

// getAppIcon serves an installed App's icon to a User who may open it, for
// the launcher: the icon its Source's App Package names. To everyone else
// the App is not there.
func (s *server) getAppIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	hidden, err := s.Restrictions.RestrictedOut(r.Context(), currentUser(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if hidden[id] {
		writeError(w, http.StatusNotFound, "not_installed", "no installed App has this id")
		return
	}
	if !s.requireInstalled(w, r, id) {
		return
	}
	listing, err := s.Shop.Get(r.Context(), id)
	var b []byte
	if err == nil {
		b, err = s.Shop.File(r.Context(), id, listing.Manifest.Icon)
	}
	switch {
	case errors.Is(err, sources.ErrNotListed), errors.Is(err, sources.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "no_icon", "the App's Source lists no icon for it")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", imageType(listing.Manifest.Icon))
	w.Header().Set("Cache-Control", "private, max-age=300")
	// An SVG icon must never run as a document.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	_, _ = w.Write(b)
}

// imageType is the media type of an icon or screenshot, by the extensions
// the checker allows.
func imageType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	}
	return "application/octet-stream"
}

// shopApps describes listings as the Shop shows them.
func (s *server) shopApps(w http.ResponseWriter, r *http.Request, listings []sources.Listing) ([]shopAppJSON, bool) {
	installed, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	kept, err := s.Lifecycle.HasKeptData(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	isInstalled := map[string]bool{}
	for _, a := range installed {
		isInstalled[a.ID] = true
	}
	out := make([]shopAppJSON, 0, len(listings))
	for _, l := range listings {
		m := l.Manifest
		file := func(name string) string {
			return Prefix + "/shop/" + url.PathEscape(m.ID) + "/files/" + escapePath(name)
		}
		settings := make([]settingJSON, 0, len(m.Settings))
		for _, st := range m.Settings {
			settings = append(settings, settingJSON{Key: st.Key, Label: st.Label, Type: st.Type, Default: st.Default, Required: st.Required})
		}
		screenshots := make([]string, 0, len(m.Screenshots))
		for _, sc := range m.Screenshots {
			screenshots = append(screenshots, file(sc))
		}
		needs := needsJSON{Databases: []databaseJSON{}, Storage: []string{}, Secrets: []string{}}
		for _, db := range m.Needs.Databases {
			needs.Databases = append(needs.Databases, databaseJSON{Name: db.Name, Engine: db.Engine})
		}
		for _, st := range m.Needs.Storage {
			needs.Storage = append(needs.Storage, st.Name)
		}
		for _, sec := range m.Needs.Secrets {
			needs.Secrets = append(needs.Secrets, sec.Name)
		}
		var sister *sisterAppJSON
		if m.SisterApp != nil {
			sister = &sisterAppJSON{AppStore: m.SisterApp.Stores.AppStore, PlayStore: m.SisterApp.Stores.PlayStore}
		}
		icon := ""
		if m.Icon != "" {
			icon = file(m.Icon)
		}
		out = append(out, shopAppJSON{
			ID: m.ID, Name: m.Name, Version: m.Version, Description: m.Description,
			Category: m.Category, License: m.License, Author: m.Author,
			Source: string(l.Source), Unreviewed: l.Unreviewed(),
			Icon: icon, Screenshots: screenshots, Needs: needs, SisterApp: sister,
			Installed: isInstalled[m.ID], KeptData: kept[m.ID], Settings: settings,
		})
	}
	return out, true
}

// escapePath escapes each segment of a slash-separated path.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// refreshShop fetches the Sources now, switches Apps the Official Source
// has promoted over to it, and answers with the Shop.
func (s *server) refreshShop(w http.ResponseWriter, r *http.Request) {
	fetchErr := s.Shop.Refresh(r.Context())
	// What was fetched still counts, even if one Source failed.
	if _, err := s.Lifecycle.FollowPromotions(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	}
	if fetchErr != nil {
		if s.Log != nil {
			s.Log.Warn("refreshing Sources", "err", fetchErr)
		}
		writeError(w, http.StatusBadGateway, "source_unreachable", "a Source could not be fetched; the Shop shows what was fetched before")
		return
	}
	s.getShop(w, r)
}

// listApps answers the installed Apps the signed-in User may open: their
// home screen. An Admin managing Apps asks for ?all=true, every installed
// App whoever may open it.
func (s *server) listApps(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "true" {
		s.adminOnly(s.listAllApps)(w, r)
		return
	}
	hidden, err := s.Restrictions.RestrictedOut(r.Context(), currentUser(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeApps(w, r, hidden)
}

func (s *server) listAllApps(w http.ResponseWriter, r *http.Request) { s.writeApps(w, r, nil) }

// writeApps answers the installed Apps but those in hidden.
func (s *server) writeApps(w http.ResponseWriter, r *http.Request, hidden map[string]bool) {
	apps, err := s.Lifecycle.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]appJSON, 0, len(apps))
	for _, a := range apps {
		if !hidden[a.ID] {
			out = append(out, s.toAppJSON(a))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// installApp installs an App from the Shop with the settings the Admin
// filled in ({"appId": ..., "settings": {"KEY": value}}) and answers once
// it is up, or once a failed install has been rolled back.
func (s *server) installApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AppID    string         `json:"appId"`
		Settings map[string]any `json:"settings"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	app, err := s.Lifecycle.Install(r.Context(), in.AppID, in.Settings)
	var refused *lifecycle.RefusedError
	var badSettings *lifecycle.SettingsError
	var tooNew *provisioner.DataTooNewError
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, map[string]any{"app": s.toAppJSON(app)})
	case errors.Is(err, sources.ErrNotListed):
		writeError(w, http.StatusNotFound, "not_in_shop", "no Source lists an App with this id")
	case errors.As(err, &refused):
		writeError(w, http.StatusUnprocessableEntity, "package_refused", err.Error())
	case errors.As(err, &badSettings):
		writeError(w, http.StatusUnprocessableEntity, "invalid_settings", apppackage.FormatProblems(badSettings.Problems))
	case errors.As(err, &tooNew):
		writeError(w, http.StatusConflict, "data_too_new",
			"the App's kept data was written by a newer version than this one, which cannot read it: "+tooNew.Error())
	case errors.Is(err, provisioner.ErrFull):
		writeError(w, http.StatusInsufficientStorage, "no_redis_database_free", "every Redis database the Hub has is in use")
	case errors.Is(err, provisioner.ErrUnsupported):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_need", err.Error())
	case errors.Is(err, lifecycle.ErrAlreadyInstalled):
		writeError(w, http.StatusConflict, "already_installed", "this App is already installed")
	case errors.Is(err, lifecycle.ErrAddressTaken):
		writeError(w, http.StatusConflict, "address_taken", "another installed App already has this App's address")
	case errors.Is(err, lifecycle.ErrNoAppDomain):
		writeError(w, http.StatusConflict, "no_app_domain", err.Error())
	default:
		if s.Log != nil {
			s.Log.Error("install failed", "app", in.AppID, "err", err)
		}
		writeError(w, http.StatusBadGateway, "install_failed", "the install failed and was rolled back: "+err.Error())
	}
}
