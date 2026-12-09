# Remote access moves the issuer and ends HTTPS at Cloudflare

Superseded by ADR 0012: the Tunnel is no longer optional, and the Hub no longer has its own certificate authority.

Remote Access runs a Cloudflare Tunnel from the Admin's own Cloudflare account to a plain-HTTP Caddy server on the Core. Cloudflare's edge ends HTTPS, so Cloudflare can see the traffic through the tunnel; the Hub says so before the Admin turns it on. This is the one place where the Hub does not end HTTPS itself (ADR 0001), and it is opt-in.

While remote access is on, the Hub has one OpenID Connect issuer, `https://hub.<domain>/oidc`, and every App is told its remote address in `OLLINONE_APP_URL`. Turning it on or off moves both and recreates every App's containers with the new values, with no reinstall. We chose one issuer at a time over an issuer per request's host because an App knows the Hub by the one issuer it is handed, and its sign-in redirects must work from anywhere. The cost: while remote access is on, signing in to Apps goes through Cloudflare even at home, and tokens issued before a switch stop being accepted, so Users sign in again.

## Considered Options

- **An issuer per host**, local at home and remote away. Rejected: an App validates one issuer and sends browsers to one authorization endpoint.
- **A Cloudflare API token** so the Hub sets the tunnel's routes itself. Deferred: pasting the tunnel token and adding two routes by hand keeps the Hub from holding a token with wider powers over the Admin's account.
