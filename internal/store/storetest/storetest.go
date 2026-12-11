// Package storetest gives unit tests a real PostgreSQL holding the Hub's
// own database, for what only a real one shows: locks, transactions and
// how many connections a module needs at once.
package storetest

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arthursyberg/OllinOne/internal/store"
)

// Server is a throwaway PostgreSQL server, reached only through a socket
// in its own temporary folder.
type Server struct{ dir string }

// Start starts a Server that lasts as long as the test. Without PostgreSQL
// installed the test is skipped, except in CI, where it fails.
func Start(t testing.TB) *Server {
	t.Helper()
	initdb, postgres := find("initdb"), find("postgres")
	if initdb == "" || postgres == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("storetest: PostgreSQL's initdb and postgres are not installed")
		}
		t.Skip("needs PostgreSQL's initdb and postgres on this machine")
	}
	// Not t.TempDir: the test's name would make the socket's path longer
	// than sockets allow.
	dir, err := os.MkdirTemp("", "hubdb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	data := filepath.Join(dir, "data")
	if out, err := exec.Command(initdb, "--pgdata", data, "--username", "hub", "--auth", "trust",
		"--encoding", "UTF8", "--no-locale", "--no-sync").CombinedOutput(); err != nil {
		t.Fatalf("storetest: initdb: %v\n%s", err, out)
	}
	var log bytes.Buffer
	cmd := exec.Command(postgres, "-D", data, "-k", dir, "-p", "5432", "-c", "listen_addresses=", "-c", "fsync=off")
	// PostgreSQL refuses to start on macOS without a locale.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatalf("storetest: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("PostgreSQL's log:\n%s", log.Bytes())
		}
	})
	return &Server{dir: dir}
}

// Open opens the Hub's database on the Server as the Hub does, with a pool
// of at most conns connections. With one, work that needs a second while
// it holds the first never ends, however few requests run at once.
func (s *Server) Open(t testing.TB, conns int) *pgxpool.Pool {
	t.Helper()
	q := url.Values{"host": {s.dir}, "port": {"5432"}, "pool_max_conns": {fmt.Sprint(conns)}}
	db, err := store.Open(context.Background(), "postgres://hub@/postgres?"+q.Encode(), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// find returns the path of one of PostgreSQL's programs, or "". Debian and
// Ubuntu keep them out of PATH.
func find(name string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if paths, _ := filepath.Glob("/usr/lib/postgresql/*/bin/" + name); len(paths) > 0 {
		return paths[len(paths)-1]
	}
	return ""
}
