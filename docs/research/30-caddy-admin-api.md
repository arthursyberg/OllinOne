# Caddy admin API – Router (tickets #8, #13, #21, #24)

Sources: Caddy source `github.com/caddyserver/caddy/v2@v2.11.9` (modules/caddypki/{ca.go,crypto.go}, modules/caddytls/internalissuer.go), `caddy adapt` output, caddyserver.com/docs/api. Image `caddy:2.11.9-alpine` (`caddy@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0`).
Everything below was **run** against caddy 2.11.9 in Docker: /load, route append/insert/patch/delete by @id, HTTPS with our own root CA verified by curl `--cacert`, forward-auth 302 + header copy.

Note: Caddy's Go module v2.11.9 needs Go 1.26 – irrelevant, we only talk HTTP to the official image. Don't import Caddy.

## Running

```
caddy run --config /etc/ollinone/caddy-boot.json --resume
```
- `--resume` loads `/config/caddy/autosave.json` (last config pushed via API) if present → routes survive Caddy restarts. Mount `/config` and `/data` as volumes. The Hub should still re-push full config on its own start (source of truth = Hub DB).
- Boot config: `{"admin":{"listen":"0.0.0.0:2019"},"apps":{}}`. **Admin API has no auth** → bind it only on a Docker network that only Hub+Caddy join (never publish 2019). Alternative: `"admin":{"listen":"unix//run/caddy/admin.sock"}` on a shared volume (needs Go HTTP client with unix dialer; `Host` header must be empty-ish – Caddy checks `origins`; simplest is TCP on private network).
- Admin enforces Host/Origin: requests to `caddy:2019` worked from another container with default settings (2.11). If you hit "host not allowed", set `"admin":{"listen":"0.0.0.0:2019","origins":["caddy:2019"]}`.

## API cheatsheet (all JSON)

| op | request |
|---|---|
| replace whole config | `POST /load` body=full config (atomic, rolls back on error, returns 400 with message) |
| read | `GET /config/apps/http/servers/hub/routes` (response has `Etag`) |
| append route | `POST /config/apps/http/servers/hub/routes` body=route object |
| insert at index | `PUT /config/apps/http/servers/hub/routes/0` |
| replace by id | `PATCH /id/app-<appid>` body=route (or sub-path `/id/x/match/0/host`) |
| delete by id | `DELETE /id/app-<appid>` → 200; unknown id → 404 `unknown object ID` |
| optimistic concurrency | send `If-Match: <Etag>` → 412 if changed |

`"@id"` on any object makes `/id/<id>` addressable. Recommendation: **Hub always builds the full config from DB and POSTs /load** (idempotent, easy to reason about, atomic). Use per-id PATCH only if config grows large. /load with unchanged config is a no-op.

## Config the Hub generates (verified)

```json
{
  "admin": {"listen": "0.0.0.0:2019"},
  "apps": {
    "pki": {"certificate_authorities": {"ollinone": {
      "name": "OllinOne Hub CA",
      "install_trust": false,
      "root": {"certificate": "/pki/root.crt", "private_key": "/pki/root.key"}
    }}},
    "tls": {"automation": {"policies": [
      {"issuers": [{"module": "internal", "ca": "ollinone", "lifetime": "168h"}]}
    ]}},
    "http": {"servers": {"hub": {
      "listen": [":443"],
      "routes": [
        {"@id": "hub", "match": [{"host": ["hub.home.arpa"]}], "terminal": true,
         "handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "hub:8080"}]}]},
        {"@id": "app-files", "match": [{"host": ["files.home.arpa"]}], "terminal": true,
         "handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "ollinone-app-files-web:8080"}]}]}
      ]
    }}}
  }
}
```
- Policy without `subjects` = catch-all → every host gets a cert from our CA; Caddy never tries ACME (important: remote domain names would otherwise trigger Let's Encrypt attempts).
- `install_trust: false` – otherwise Caddy tries to install the root into the container trust store (logs warnings / needs root).
- HTTP→HTTPS redirect on :80 is added automatically (automatic_https). Publish 80 and 443 only on Caddy.
- Upstream `dial` uses the container name/alias on the App's network; Caddy must be connected to every App network (see 20-docker-go-sdk.md).

## Using our own CA cert + key (#21: CA survives restarts/updates)

- `root.certificate` / `root.private_key` are **file paths** (only format `pem_file` exists in 2.11.9). The Hub generates the root (ECDSA P-256, 10y, `CA:TRUE`, `keyCertSign`) once, stores it in Hub state (encrypted, backed up), and writes PEMs to a volume shared read-only with Caddy (`/pki`). Key file must be readable by Caddy's uid (root in the official image).
- Caddy then generates and **stores an intermediate** in `/data/caddy/pki/authorities/ollinone/intermediate.{crt,key}` (7-day default lifetime, auto-renewed). Leaf certs are signed by the intermediate → devices only need to trust the root. If you want the intermediate also under Hub control, set `"intermediate": {"certificate": ..., "private_key": ...}`.
- Leaf lifetime default for internal issuer is 12h; set `lifetime` (≤ intermediate lifetime). iOS/macOS reject >825-day leafs; short is fine.
- Root download for devices (#21) = serve the Hub's own copy of root.crt (DER `.cer` for Windows/Android, PEM for Linux, `.mobileconfig` optional for iOS). Caddy also exposes `GET /pki/ca/ollinone` on the admin API (JSON with `root_certificate`), but the Hub has it anyway.

## Forward-auth pattern (verified)

Caddyfile `forward_auth` is just `reverse_proxy` with `rewrite` + `handle_response`. JSON per App route:
```json
{"@id": "app-files", "match": [{"host": ["files.home.arpa"]}], "terminal": true,
 "handle": [{"handler": "subroute", "routes": [{"handle": [
   {"handler": "reverse_proxy", "upstreams": [{"dial": "hub:8080"}],
    "rewrite": {"method": "GET", "uri": "/api/v1/forward-auth?app=files"},
    "headers": {"request": {"set": {"X-Forwarded-Method": ["{http.request.method}"],
                                     "X-Forwarded-Uri": ["{http.request.uri}"]}}},
    "handle_response": [{"match": {"status_code": [2]}, "routes": [
      {"handle": [{"handler": "headers", "request": {"set": {
        "X-Ollinone-User": ["{http.reverse_proxy.header.X-Ollinone-User}"]}}}]}]}]},
   {"handler": "reverse_proxy", "upstreams": [{"dial": "ollinone-app-files-web:8080"}]}
 ]}]}]}
```
- Hub answers 2xx → request continues to the App (with copied headers); any other status (e.g. 302 to Hub login, 403) is returned to the browser as-is. Verified: no cookie → `302 Location: https://hub…/login`; good cookie → App content.
- Original Host, Cookie headers are forwarded to the auth endpoint (`X-Forwarded-Host` is set by reverse_proxy).
- **Is forward-auth needed?** Spec: restriction is enforced in OIDC authorization (#13) and Apps do their own OIDC. Forward-auth adds a second gate (blocks unauthenticated access to App routes, e.g. unauthenticated endpoints of a badly written App) but breaks: Sister App API calls (bearer tokens, no Hub cookie), App notice endpoints, OIDC callbacks if the Hub cookie is per-host. The Hub cookie must be scoped to the parent domain (`Domain=home.arpa`… not possible for public-suffix-like names; works for `hub.example.com` parent). → Decision: MVP without forward-auth (OIDC restriction only), or forward-auth that passes through requests carrying `Authorization: Bearer`. Recommend OIDC-only for MVP.
- Must strip any client-supplied `X-Ollinone-User` (Caddyfile adds a `delete` step; do that too if used).

## Gotchas

- Route order matters only with overlapping matchers; host matchers per App are disjoint. Keep a final catch-all (`404` or redirect to Hub) **last** → insert App routes with `PUT .../routes/<n>` or just regenerate with /load.
- Remote access (#24): add the remote host to the same route's `host` list (`PATCH /id/app-x/match/0/host`). Cloudflare terminates public TLS; cloudflared → Caddy hits `https://caddy:443` with SNI = public host, so Caddy serves a cert from our CA → cloudflared needs `originServerName`/`caPool` or `noTLSVerify` (configured in the Cloudflare dashboard for token tunnels). Alternative: an extra plain-HTTP server `"listen": [":8081"]` reachable only on the cloudflared network, with `"automatic_https": {"disable": true}` for that server – simpler and avoids origin TLS config. See 60-cloudflared.md.
- Errors from /load are synchronous; a config referencing missing PKI files fails the whole load (good: atomic).
- Hostnames: `.home.arpa` is the RFC 8375 home-network name; `.local` collides with mDNS. LAN name resolution for `<app>.<hub-domain>` needs DNS (router) or a wildcard – the Core doesn't run a DNS server per spec → decision needed (mDNS can't do wildcards; per-App mDNS CNAMEs via avahi publish is possible).

## Correction (verified on Caddy 2.11.9 while building #6)

A TLS connection policy without `subjects` is not enough: Caddy then issues certificates for `.home.arpa` names from its own "local" CA. List every host in the policy's `subjects` (the Router does this) to make Caddy serve the Hub CA's certificates.
