package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/arthursyberg/OllinOne/internal/pairing"
)

// Pairing: a signed-in User asks for a Pairing code for an App with a
// Sister App and the front end shows it as a QR code; the Sister App,
// which has no session, trades the code for its tokens. Users see and
// disconnect their phones; Admins see and disconnect anyone's.
func (s *server) routesPairing(mux *http.ServeMux) {
	mux.HandleFunc("POST "+Prefix+"/apps/{id}/pairing", s.signedIn(s.startPairing))
	mux.HandleFunc("POST "+Prefix+"/pairing", s.exchangePairing)
	mux.HandleFunc("GET "+Prefix+"/me/devices", s.signedIn(s.listMyDevices))
	mux.HandleFunc("DELETE "+Prefix+"/me/devices/{id}", s.signedIn(s.disconnectMyDevice))
	mux.HandleFunc("GET "+Prefix+"/users/{username}/devices", s.adminOnly(s.listUserDevices))
	mux.HandleFunc("DELETE "+Prefix+"/users/{username}/devices/{id}", s.adminOnly(s.disconnectUserDevice))
}

type pairingCodeJSON struct {
	AppID     string    `json:"appId"`
	Code      string    `json:"code"`
	Hub       string    `json:"hub"`
	URI       string    `json:"uri"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// startPairing issues a Pairing code. The QR code holds the Hub's own
// address, the one its OpenID Connect issuer is under.
func (s *server) startPairing(w http.ResponseWriter, r *http.Request) {
	c, err := s.Pairing.Start(r.Context(), currentUser(r).ID, r.PathValue("id"))
	if err != nil {
		s.pairingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, pairingCodeJSON{AppID: c.AppID, Code: c.Code, Hub: c.Hub,
		URI: c.URI(), ExpiresAt: c.ExpiresAt})
}

// exchangePairing is called by a Sister App: {"code": ..., "device": "Ana's
// phone"}. It answers with the refresh token and where to use it.
func (s *server) exchangePairing(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code   string `json:"code"`
		Device string `json:"device"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.Pairing.Exchange(r.Context(), in.Code, in.Device)
	if err != nil {
		s.pairingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pairedJSON{DeviceID: c.DeviceID, AppID: c.AppID, Username: c.Username,
		Issuer: c.Issuer, ClientID: c.ClientID, RefreshToken: c.RefreshToken})
}

type pairedJSON struct {
	DeviceID     int64  `json:"deviceId"`
	AppID        string `json:"appId"`
	Username     string `json:"username"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	RefreshToken string `json:"refreshToken"`
}

type deviceJSON struct {
	ID          int64     `json:"id"`
	AppID       string    `json:"appId"`
	AppName     string    `json:"appName"`
	Name        string    `json:"name"`
	ConnectedAt time.Time `json:"connectedAt"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
}

func (s *server) listDevices(w http.ResponseWriter, r *http.Request, username string) {
	devices, err := s.Pairing.Devices(r.Context(), username)
	if err != nil {
		s.pairingError(w, r, err)
		return
	}
	out := make([]deviceJSON, len(devices))
	for i, d := range devices {
		out[i] = deviceJSON{ID: d.ID, AppID: d.AppID, AppName: d.AppName, Name: d.Name,
			ConnectedAt: d.ConnectedAt, LastSeenAt: d.LastSeenAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *server) disconnectDevice(w http.ResponseWriter, r *http.Request, username string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.pairingError(w, r, pairing.ErrNotFound)
		return
	}
	if err := s.Pairing.Disconnect(r.Context(), username, id); err != nil {
		s.pairingError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listMyDevices(w http.ResponseWriter, r *http.Request) {
	s.listDevices(w, r, currentUser(r).Username)
}

func (s *server) disconnectMyDevice(w http.ResponseWriter, r *http.Request) {
	s.disconnectDevice(w, r, currentUser(r).Username)
}

func (s *server) listUserDevices(w http.ResponseWriter, r *http.Request) {
	s.listDevices(w, r, r.PathValue("username"))
}

func (s *server) disconnectUserDevice(w http.ResponseWriter, r *http.Request) {
	s.disconnectDevice(w, r, r.PathValue("username"))
}

func (s *server) pairingError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pairing.ErrNoSisterApp):
		writeError(w, http.StatusNotFound, "no_sister_app", "this App is not installed or has no phone app")
	case errors.Is(err, pairing.ErrCodeInvalid):
		writeError(w, http.StatusGone, "pairing_code_invalid", err.Error())
	case errors.Is(err, pairing.ErrNotAllowed):
		writeError(w, http.StatusForbidden, "app_not_allowed", err.Error())
	case errors.Is(err, pairing.ErrBadDeviceName):
		writeError(w, http.StatusUnprocessableEntity, "bad_device_name", err.Error())
	case errors.Is(err, pairing.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such User or phone")
	default:
		s.internalError(w, r, err)
	}
}
