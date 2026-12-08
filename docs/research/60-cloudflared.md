# cloudflared – Remote Access (ticket #24)

Sources: developers.cloudflare.com/cloudflare-one/connections/connect-networks/ (run tunnel, metrics, remotely-managed tunnels), `cloudflared tunnel --help`. Image `cloudflare/cloudflared:2026.12.0` (`cloudflare/cloudflared@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254`, version 2026.12.0, built 2026-12-03). Run in Docker here; the sandbox can't reach Cloudflare's edge, so the **connected** state was not observable – the not-connected state was.

## Run (as a Hub-managed container)

```
image:      cloudflare/cloudflared:2026.12.0@sha256:…   (distroless, user 65532:65532, entrypoint ["cloudflared"], cmd ["version"])
env:        TUNNEL_TOKEN=<token pasted by Admin>        (or TUNNEL_TOKEN_FILE=/run/secrets/tunnel-token)
cmd:        ["tunnel", "--no-autoupdate", "--metrics", "0.0.0.0:2000", "run"]
network:    a "remote" network shared with Caddy (and Hub for probing); egress to internet required (not Internal)
caps:       CapDrop ALL, read-only rootfs, no-new-privileges all fine (outbound only, no listening ports besides metrics)
restart:    unless-stopped
healthcheck: ["CMD", "cloudflared", "tunnel", "--metrics", "127.0.0.1:2000", "ready"]   # image has no shell/curl
```
Flags go **before** `run` (they are `tunnel` options). `--metrics` without a value binds a random port from 20241–20245 → always set it.
Token = base64 of JSON `{"a":"<account tag>","t":"<tunnel UUID>","s":"<base64 secret>"}` → the Hub can decode it to validate shape and show the tunnel ID before starting (a synthesized token of this shape was accepted by cloudflared's parser).

## Verifying the tunnel is connected (verified endpoints)

- `GET http://<cf>:2000/ready` → `{"status":503,"readyConnections":0,"connectorId":"…"}` with HTTP **503** until ≥1 connection to the edge is registered; **200** with `readyConnections` ≥1 once connected (normally 4). This is the check to use.
- `cloudflared tunnel --metrics 127.0.0.1:2000 ready` → exit 1 when /ready ≠ 200 (verified), exit 0 when ready. Use as Docker healthcheck.
- `GET /healthcheck` → `200 OK` always (liveness only) – useless for connectivity.
- `GET /metrics` Prometheus: `cloudflared_tunnel_ha_connections` showed **1 while readyConnections was 0** (dial in progress) → don't rely on it.
- Hub flow for "check before saving": start container with the token → poll `/ready` every 1 s for up to ~30 s → 200 = success (save, tell Router the remote domain); else stop/remove the container and show the last log lines (`ContainerLogs`) – an invalid token logs `Unauthorized`/`Invalid tunnel secret`; no internet logs `Could not lookup srv records … argotunnel.com` and **the process exits** (it exits on SRV lookup failure at startup; with `--edge ip:7844` it keeps retrying).
- End-to-end check (optional): from the Hub, `GET https://<remote-domain>/.well-known/ollinone-ping` and match a nonce → proves DNS + public hostname routing, not just the connector.

## Ingress for token tunnels (Admin guide content)

Token (`run --token`) tunnels are **remotely managed**: public hostname → service mapping lives in the Cloudflare dashboard (Zero Trust → Networks → Tunnels → Public Hostnames), not in a local config. The guide must tell the Admin to add:
- `hub.<domain>` and `*.<domain>` (or one entry per App) → service `http://caddy:8081` (see below). Wildcard public hostnames need a proxied DNS record `*` CNAME `<tunnel-id>.cfargotunnel.com` – check the dashboard creates it, else the Admin adds it.
- Free Universal SSL covers `<domain>` and `*.<domain>` (one level only). App addresses must therefore be `<app>.<domain>`, not `<app>.hub.<domain>`, unless the Admin buys Advanced Certificate Manager.
- Alternative that removes dashboard steps: ask for a Cloudflare API token instead and have the Hub configure ingress via the API (`PUT /accounts/{acct}/cfd_tunnel/{id}/configurations`). Spec says "paste tunnel token" → keep dashboard steps for MVP.

## Origin = Caddy

- Simplest: a dedicated plain-HTTP Caddy server for the tunnel, e.g. `"remote": {"listen": [":8081"], "automatic_https": {"disable": true}, "routes": [ …same host routes with remote hostnames… ]}`, reachable only on the cloudflared↔Caddy network. Cloudflare→cloudflared is already TLS; cloudflared→Caddy is an internal Docker hop.
- Or `https://caddy:443` with origin setting "No TLS Verify" (dashboard) or `originServerName` + CA pool – extra Admin steps; avoid.
- Caddy sees `Host: <app>.<domain>`; client IP is in `Cf-Connecting-Ip` (configure Caddy `trusted_proxies` only for the remote server if logging IPs).
- Apps get `X-Forwarded-Proto: http` from the plain server → set `header_up X-Forwarded-Proto https` on the remote server's reverse_proxy so Apps build https URLs/redirect URIs.

## Gotchas

- `--no-autoupdate`: always pass it; the Hub/Updater owns image versions (the image entrypoint is just `cloudflared`).
- Turning remote access off = stop+remove the container (the tunnel shows "down" in Cloudflare; DNS keeps pointing at it → 530/1033 errors for visitors, fine).
- The token is a secret (Hub Secrets, encrypted at rest); don't put it in container `Cmd` (visible in `docker inspect`); env is also visible in inspect – `TUNNEL_TOKEN_FILE` with a tmpfs/secret mount is better.
- Cloudflare sees plaintext traffic (TLS terminates at their edge) – the spec requires saying so (#24).
- Tests: Seam 1 can't reach Cloudflare. Test the Hub's flow with a fake: a stub container that serves `/ready` 503→200 on :2000 (inject image name via config), and assert the Router adds remote hosts. Real-tunnel check is manual.
