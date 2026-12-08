# Seam 1 integration tests

These tests start a real Hub with real Docker, PostgreSQL and Caddy and drive
it only the way the outside world can: through the Hub API (`/api/v1/...`),
later the OIDC endpoints, and App routes, all over HTTPS. They never reach
into a Hub module or assert on how Docker or Caddy were called.

## Running

Needs Docker (with Compose v2), Go and Node.js on the host.

```sh
go test -tags integration ./test/integration/...          # everything
go test -tags integration -run TestAdminSignsInAndOut ./test/integration/
```

The harness builds the front end (only if `web/dist/index.html` is missing),
cross-compiles `cmd/hub` into `.build/hub` and packages it with the
`hub-prebuilt` target of `deploy/hub/Dockerfile`. To test an image built
some other way (for example the full source build), set
`OLLINONE_HUB_IMAGE=<image>` and the harness uses it as is.

Unit tests are plain `go test ./...`; the `integration` build tag keeps these
tests out of it.

## Writing a test

```go
//go:build integration

package integration

func TestSomething(t *testing.T) {
	t.Parallel()
	hub := harness.Start(t)                 // fresh Hub stack, torn down after the test
	admin := hub.Client(t)                  // a browser: own cookie jar, trusts only the Hub's CA
	setUpFirstAdmin(t, hub, "ana")          // helper in session_test.go
	r := admin.Post("/api/v1/session", map[string]string{"username": "ana", "password": "..."})
	if r.StatusCode != http.StatusOK { t.Fatalf("%s %s", r.Status, r.Body) }
}
```

What the harness gives you (`test/integration/harness`):

- `harness.Start(t, opts...)` starts `deploy/compose.yaml` as its own Compose
  project with a random name and random `127.0.0.1` ports, waits until the Hub
  answers over HTTPS, and removes containers, networks and volumes when the
  test ends. If the test failed, the stack's logs are printed first.
  Options: `harness.WithEnv("OLLINONE_...", value)` sets a Hub setting (any
  variable `deploy/compose.yaml` passes through), `harness.WithHost(name)`
  changes the Hub's address (default `hub.home.arpa`).
- `hub.Client(t)` is an HTTPS client that resolves the Hub's address to the
  stack, trusts only the Hub's root CA, keeps cookies and does not follow
  redirects. `Get`, `Post`, `Do`, `DoWithHeaders` and `DoURL` return a fully read
  `*harness.Response`; `r.JSON(t, &v)` decodes it. `Cookies`/`SetCookies` move
  a session between clients.
- `hub.RootCA()` is the Hub's root certificate, `hub.Restart(t, services...)`
  restarts services (all by default) and waits for HTTPS again, and
  `hub.Compose(t, args...)` runs any `docker compose` command on the stack.

Rules, because several runs share one Docker host:

- Every test gets its own stack via `harness.Start`; mark tests
  `t.Parallel()`.
- Never use fixed host ports, container names or Compose project names.
  Create Docker objects through the stack's Compose project, or label/name
  them with the project's random name and remove them in `t.Cleanup`.
- Assert only on what an Admin, User, App or Sister App could observe.
  `hub.Compose` is for setting up conditions (restarting, simulating a lost
  volume), not for peeking at state.

## Adding fixture Apps (later tickets)

Fixture App Packages live in `test/fixtures/apps/<name>/`, each with its
manifest and a `Dockerfile` for its images; fixture Source Git repos live in
`test/fixtures/sources/`. The fixture App should be as small as possible and
record what it sees (OIDC sign-ins, notices, database access) behind its own
HTTP routes, so tests observe it through its App route rather than by
inspecting containers.

To use one:

1. Build its image in the harness the same way the Hub image is built: once
   per test binary, tagged with a random suffix, removed in `harness.Cleanup`.
   Add a `harness.FixtureImage(t, "<name>")` helper next to `hubImage` when
   the first fixture App arrives.
2. Images must be pinned by digest in the manifest; write the built image's
   digest into the package the test serves (fixture Sources are generated per
   test into `t.TempDir()` and served to the Hub, never edited in place).
3. Install it through the Hub API like an Admin would, then drive it through
   its App route with `client.DoURL(method, "https://<app host>/...", body)`.
   The client's transport sends every host name to the stack's Caddy, so App
   hosts need no extra setup in tests.
