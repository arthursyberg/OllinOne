package pairing_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/identity"
	"github.com/arthursyberg/OllinOne/internal/oidcprovider"
	"github.com/arthursyberg/OllinOne/internal/pairing"
	"github.com/arthursyberg/OllinOne/internal/restrictions"
	"github.com/arthursyberg/OllinOne/internal/store/storetest"
)

const notesID = "org.example.notes"

func newPairing(t *testing.T, db *pgxpool.Pool) *pairing.Pairing {
	t.Helper()
	restricted := restrictions.New(db)
	tokens, err := oidcprovider.New(context.Background(), db, identity.New(db), restricted,
		"https://hub.example.com", "http://hub:8082", nil)
	if err != nil {
		t.Fatal(err)
	}
	return pairing.New(db, tokens, restricted, 5*time.Minute)
}

// Trading a Pairing code must never need a second connection while it holds
// one: with as many phones at once as the pool has connections, each would
// wait for another's for ever.
func TestMorePhonesPairingAtOnceThanConnectionsAllFinish(t *testing.T) {
	const phones = 4
	server := storetest.Start(t)
	db := server.Open(t, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := db.Exec(ctx, `INSERT INTO apps (id, source, version, name, host, upstream, state, sister_app)
		VALUES ($1, 'official', '1.0.0', 'Notes', 'notes', 'notes:8080', 'installed', '{}')`, notesID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO oidc_clients (id, secret_hash, redirect_uris)
		VALUES ($1, '\x00', '{https://notes.example.com/callback}')`, notesID); err != nil {
		t.Fatal(err)
	}
	p := newPairing(t, server.Open(t, 1))

	// A User has one live code per App, so each phone has its own User.
	start := func(username string) (pairing.Code, error) {
		var id int64
		if err := db.QueryRow(ctx, `INSERT INTO users (username, password_hash, role)
			VALUES ($1, 'x', 'user') RETURNING id`, username).Scan(&id); err != nil {
			return pairing.Code{}, err
		}
		return p.Start(ctx, id, notesID)
	}
	codes := make([]pairing.Code, phones)
	for i := range codes {
		var err error
		if codes[i], err = start(fmt.Sprintf("user%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	errs := make([]error, phones)
	var wg sync.WaitGroup
	for i, c := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = p.Exchange(ctx, c.Code, "phone")
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}

	// A User restricted out since their code was shown still gets nothing.
	late, err := start("late")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restrictions.New(db).Set(ctx, notesID, restrictions.Restriction{Restricted: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exchange(ctx, late.Code, "phone"); !errors.Is(err, pairing.ErrNotAllowed) {
		t.Fatalf("a restricted User's code gave %v, want ErrNotAllowed", err)
	}
}
