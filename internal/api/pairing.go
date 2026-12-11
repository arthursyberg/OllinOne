package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/arthursyberg/OllinOne/internal/pairing"
)

// Users see and disconnect their connected phones; Admins see and
// disconnect anyone's. The QR code that connects one comes with the App
// (see appJSON), and the phone signs in through the Provider (see
// app_sign_in.go).
func (s *server) routesPairing(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"/me/devices", s.signedIn(s.listMyDevices))
	mux.HandleFunc("DELETE "+Prefix+"/me/devices/{id}", s.signedIn(s.disconnectMyDevice))
	mux.HandleFunc("GET "+Prefix+"/users/{username}/devices", s.adminOnly(s.listUserDevices))
	mux.HandleFunc("DELETE "+Prefix+"/users/{username}/devices/{id}", s.adminOnly(s.disconnectUserDevice))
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
	case errors.Is(err, pairing.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such User or phone")
	default:
		s.internalError(w, r, err)
	}
}
