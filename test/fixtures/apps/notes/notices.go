package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DeletedUser is who a shared item is credited to once its owner is
// deleted (ADR 0007).
const DeletedUser = "deleted user"

// notices receives Core notices, as every App must:
//
//	POST /ollinone/notices   a notice from the Hub; answered 204 once acted on
//	GET  /ollinone/notices   the notices it acted on, oldest first
//	POST /notices/refuse     answer notices 503 from now on, as an App that is down would
//	POST /notices/accept     act on notices again
//
// A User Deletion notice erases every note the User owns that is not
// shared, and credits their shared notes to "deleted user". The notice is
// trusted only if the Hub's signature (OllinOne-Signature) checks out
// against OLLINONE_NOTICE_KEY and it names this App; acting on one twice
// does no harm, as the Hub may send it again.
func newNotices(mux *http.ServeMux, db *pgxpool.Pool) {
	var refusing atomic.Bool
	mux.HandleFunc("POST /ollinone/notices", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !signedByHub(body, r.Header.Get("OllinOne-Signature")) {
			http.Error(w, "not signed by the Hub", http.StatusUnauthorized)
			return
		}
		var n struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			App     string `json:"app"`
			Subject string `json:"subject"`
		}
		if err := json.Unmarshal(body, &n); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if n.App != os.Getenv("OLLINONE_OIDC_CLIENT_ID") {
			http.Error(w, "this notice is for another App", http.StatusBadRequest)
			return
		}
		if refusing.Load() {
			http.Error(w, "refusing notices on purpose", http.StatusServiceUnavailable)
			return
		}
		if n.Type != "user.deleted" {
			// An App ignores notice types it does not know, but
			// acknowledges them so the Hub stops sending them.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		err = pgx.BeginFunc(r.Context(), db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `DELETE FROM notes WHERE owner = $1 AND NOT shared`, n.Subject); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `UPDATE notes SET owner = $2 WHERE owner = $1`, n.Subject, DeletedUser); err != nil {
				return err
			}
			_, err := tx.Exec(r.Context(), `INSERT INTO notices_received (id, subject) VALUES ($1, $2)`, n.ID, n.Subject)
			return err
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		log.Printf("erased deleted User %s", n.Subject)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /ollinone/notices", func(w http.ResponseWriter, r *http.Request) {
		type received struct {
			ID         string    `json:"id"`
			Subject    string    `json:"subject"`
			ReceivedAt time.Time `json:"receivedAt"`
		}
		rows, err := db.Query(r.Context(), `SELECT id, subject, received_at FROM notices_received ORDER BY seq`)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (received, error) {
			var n received
			return n, r.Scan(&n.ID, &n.Subject, &n.ReceivedAt)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"notices": append([]received{}, out...)})
	})
	mux.HandleFunc("POST /notices/refuse", func(w http.ResponseWriter, _ *http.Request) {
		refusing.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /notices/accept", func(w http.ResponseWriter, _ *http.Request) {
		refusing.Store(false)
		w.WriteHeader(http.StatusNoContent)
	})
}

// signedByHub checks the Hub's Ed25519 signature of body with the key
// the Hub gave the App at install.
func signedByHub(body []byte, signature string) bool {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("OLLINONE_NOTICE_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key), body, sig)
}
