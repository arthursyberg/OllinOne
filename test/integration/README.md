# Seam 1 integration tests

These tests start a real Hub with real Docker, PostgreSQL and Caddy and drive
it only the way the outside world can: through the Hub API (`/api/v1/...`),
the OIDC endpoints, and App routes, through the Tunnel as Cloudflare's edge
would send them, or at the Core's own address for first-run setup. They never reach
into a Hub module or assert on how Docker or Caddy were called.

## Running

Needs Docker (with Compose v2), Go and Node.js on the host. Where the Docker
socket the Hub mounts belongs to another group than on the host (Docker
Desktop's is root's), set `OLLINONE_DOCKER_GID` (`0` there). Tests that
install fixture Apps need the Docker engine to reach a registry on the host's
`127.0.0.1`, which Docker Desktop's does not: run those on Linux.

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
	hub := harness.Start(t)                 // fresh Hub stack with its Tunnel, torn down after the test
	admin := hub.Client(t)                  // a browser through the Tunnel, with its own cookie jar
	setUpFirstAdmin(t, hub, "ana")          // helper in session_test.go
	r := admin.Post("/api/v1/session", map[string]string{"username": "ana", "password": "..."})
	if r.StatusCode != http.StatusOK { t.Fatalf("%s %s", r.Status, r.Body) }
}
```

What the harness gives you (`test/integration/harness`):

- `harness.Start(t, opts...)` starts `deploy/compose.yaml` as its own Compose
  project with a random name and random `127.0.0.1` ports (Caddy's Tunnel
  listener included, which a Core never publishes), waits until the Hub
  answers, and completes the Tunnel steps of first-run setup with the
  cloudflared stand-in at `harness.Domain`: the Hub then waits for its first
  Admin at `https://hub.<harness.Domain>` (`hub.URL`). It removes containers,
  networks and volumes when the test ends. If the test failed, the stack's
  logs are printed first. Options: `harness.WithEnv("OLLINONE_...", value)`
  sets a Hub setting (any variable `deploy/compose.yaml` passes through),
  `harness.WithHost(name)` changes the Hub's own name on the home network
  (default `hub.home.arpa`), `harness.WithDomain(domain)` and
  `harness.WithTunnelToken(harness.TunnelTokenFor(id, secret))` change the
  domain and token those steps type and paste (`hub.Domain` is the domain),
  and `harness.WithoutTunnel()` stops at the first step of setup.
- `hub.Client(t)` is an edge client: it plays Cloudflare's edge, sending every
  request (for any name) over plain HTTP to Caddy's Tunnel listener with
  `Cf-Connecting-Ip` set, while keeping `https://` addresses so cookies and
  redirects look as a browser sees them. It keeps cookies and does not follow
  redirects. `Get`, `Post`, `Do`, `DoWithHeaders` and `DoURL` return a fully
  read `*harness.Response`; `r.JSON(t, &v)` decodes it. `Cookies`/`SetCookies`
  move a session between clients.
- `hub.SetupClient(t)` is an edge client holding the setup claim of the
  browser that followed the setup link: only it may create the first Admin
  or start a Hub Restore.
- `hub.ClientAt(t, base)` is an edge client at another address, such as
  `https://hub.<another domain>` while an Admin moves the Hub there;
  `hub.MovedTo(domain)` records the move once it is verified, so `hub.URL`,
  new edge clients and the wait after a restart follow it.
- `hub.Home(t)` is a client at the Core's own address over plain HTTP, from
  the home network. The Hub has no certificate authority and nothing in the
  stack speaks HTTPS: Cloudflare's edge, which the edge client plays, ends it.
- `hub.Inside(t)` plays an App's server inside the Core: plain HTTP to
  Caddy's listener there (`http://<hub.HomeHost>:8082`, which a Core never
  publishes), where the Hub serves only its OpenID Connect issuer.
- `harness.CloudflaredStub(t)` is the stand-in for cloudflared
  (`test/fixtures/cloudflared`) every Hub runs: it answers `/ready` as
  cloudflared does, and never connects with a token whose secret is
  `refused` (`harness.TunnelToken("refused")`). Tests cannot reach Cloudflare
  itself.
- `hub.ComposeErr(args...)` runs a `docker compose` command and returns its
  error instead of failing the test.
- `hub.Restart(t, services...)`
  restarts services (all by default) and waits for the Hub again, and
  `hub.SetEnv(t, key, value)` recreates the Hub with a changed setting, and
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
hub.Client(t).DoURL(http.MethodGet, "https://notes."+harness.Domain+"/notes", nil)
```

- The first `FixtureSource` of a test binary builds every fixture image and
  pushes it to a throwaway local registry (a `registry:3` container on a
  random port), so manifests can pin images by digest as the checker
  requires. `harness.Cleanup` removes the registry and images.
- `FixtureSource` writes a Source Git repository into a temporary folder,
  with the built image's digest filled in. `FixtureApp.Edit` changes the
  manifest text first (for example to break a check, or change the App id
  to install the same App twice), and `FixtureApp.Labels` puts Docker
  labels on its image. `harness.PublishToSource` commits new
  packages to it; the Hub sees them after `POST /api/v1/shop/refresh`.
- `WithOfficialSource` mounts the repository into the Hub with a Compose
  override file and names it the Official Source.
- The edge client sends every host name to the stack's Tunnel listener, so
  App addresses need no extra setup in tests.
- To check what is left on the machine, filter Docker objects by the label
  `ollinone.instance=<hub.Project()>`; that is how an Admin would find them
  too.
