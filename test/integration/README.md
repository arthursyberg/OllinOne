# Seam 1 integration tests

These tests start a real Hub with real Docker, PostgreSQL and Caddy and drive
it only the way the outside world can: through the Hub API (`/api/v1/...`),
the OIDC endpoints, and App routes, all over HTTPS. They never reach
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
- `harness.CloudflaredStub(t)` is a local image of a stand-in for cloudflared
  (`test/fixtures/cloudflared`), for `WithEnv("OLLINONE_CLOUDFLARED_IMAGE", ...)`:
  it answers `/ready` as cloudflared does, and never connects with a token
  whose secret is `refused`. Tests cannot reach Cloudflare itself.
- `hub.ComposeErr(args...)` runs a `docker compose` command and returns its
  error instead of failing the test.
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
  volume), not for peeking at state. The one exception: remote access tests send
  requests to Caddy's server for the tunnel from inside Caddy's container,
  as cloudflared would, because nothing outside the stack can reach it.

## Fixture Apps and Sources

Fixture App Packages live in `test/fixtures/apps/<name>/`: a Go program, a
`Dockerfile` (`FROM scratch`, the binary copied in) and the package files,
with `{{IMAGE}}` where the image reference goes. `notes` is the fixture App:
it keeps notes in its PostgreSQL database, signs Users in through the Hub
(`/login`, then `/me` says who is signed in), and reports what it can see from
inside its sandbox (see the routes in its `main.go`). Each fixture App is
built in two variants: `harness.FixtureOK`, and `harness.FixtureCrash`,
which writes a note and exits at start so its install fails late.

```go
source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
hub := harness.Start(t, harness.WithOfficialSource(source))
// ... install it through POST /api/v1/apps, then:
hub.Client(t).DoURL(http.MethodGet, "https://notes."+harness.DefaultHost+"/notes", nil)
```

- The first `FixtureSource` of a test binary builds every fixture image and
  pushes it to a throwaway local registry (a `registry:3` container on a
  random port), so manifests can pin images by digest as the checker
  requires. `harness.Cleanup` removes the registry and images.
- `FixtureSource` writes a Source Git repository into a temporary folder,
  with the built image's digest filled in. `FixtureApp.Edit` changes the
  manifest text first (for example to break a check, or change the App id
  to install the same App twice). `harness.PublishToSource` commits new
  packages to it; the Hub sees them after `POST /api/v1/shop/refresh`.
- `WithOfficialSource` mounts the repository into the Hub with a Compose
  override file and names it the Official Source.
- The client's transport sends every host name to the stack's Caddy, so App
  addresses need no extra setup in tests.
- To check what is left on the machine, filter Docker objects by the label
  `ollinone.instance=<hub.Project()>`; that is how an Admin would find them
  too.
