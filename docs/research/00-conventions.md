# OllinOne implementation conventions (read first)

Spec: GitHub issue #5 (`gh api repos/arthursyberg/OllinOne/issues/5 --jq .body`). Tickets: #6–#25.
Domain: `GLOSSARY.md`, `docs/adr/` in the repo. Use glossary terms in code and docs.
Integration branch: `claude/project-thread-2g8kmo` (local repo at /home/user/OllinOne). Shared notes: /home/user/notes/ (write research here, not in the repo).

## Repo layout (decided; follow it so parallel tickets merge cleanly)

- `go.mod` at repo root, module path `github.com/arthursyberg/OllinOne`, Go 1.24 (installed at /usr/local/go).
- `cmd/hub/` – the Hub binary. `cmd/ollinone-package/` – the App Author checker CLI.
- `pkg/apppackage/` – App Package manifest types + the pure checker (public: Community Source CI imports it).
- `internal/<module>/` – one package per Hub module named in the spec (identity, oidcprovider, pairing, sources, lifecycle, provisioner, secrets, router, backup, remoteaccess, notices, updater, alerts), plus `internal/api/` (versioned HTTP JSON API under `/api/v1/`) and `internal/store/` (Hub's own PostgreSQL, migrations).
- `web/` – TypeScript front end: React, Tailwind and shadcn/ui since spec #55 (#63), built by Vite and embedded into the Hub binary, with fonts bundled (no external fetches). Screens not yet ported live in `web/src/legacy/` until #68.
- `deploy/` – compose file / container definitions for the platform (Hub, PostgreSQL, Redis, Caddy, …). One command starts it.
- `test/integration/` – Seam 1 tests, Go tests behind build tag `integration`, driving the Hub only through its HTTP API, OIDC endpoints and App routes.
- `test/fixtures/` – fixture App Packages and fixture Source Git repos.
- `core/` – Core installer image build and Seam 2 VM test.
- `.github/workflows/` – CI.

## Environment

- Docker: start the daemon if `docker info` fails: `(dockerd > /tmp/dockerd.log 2>&1 &)`. Images pull fine; Go proxy works.
- Several agents run integration tests at once on this host: never use fixed host ports or fixed container/compose project names in tests. Randomize per test run, and clean up containers/networks/volumes you create.
- Commit messages end with the attribution lines the session gave (Co-Authored-By / Claude-Session).

## Decisions taken by the orchestrator (after research notes 10–70)

- Go 1.24 stays. Pin zitadel/oidc v3.45.3 and go-redis v9.22.0. Docker SDK: github.com/moby/moby/client.
- The Redis-role server is **Valkey 9** (Redis-compatible) so each App gets its own logical db with a `db=<n>` ACL user. The manifest still says `redis`.
- One static OIDC issuer: the Hub's local address, switched to the remote domain when remote access is on.
- No Caddy forward-auth in the MVP: Apps enforce sign-in via OIDC; restrictions enforced at OIDC authorization.
- App networks: per-App Docker network joined by Caddy + the App's containers; not `internal` (Apps may reach the internet).
- LAN names: the Hub documents adding DNS entries / uses the Hub's IP-based address; do not build a DNS server.
- TPM: bind to PCR 7 and require Secure Boot when sealing; else fall back to passphrase. Encrypt the data partition only (Docker data lives there).
- Platform images are preloaded into the installer image.
- Seam 2 (QEMU) runs in GitHub Actions with KVM; it cannot run on this host.
