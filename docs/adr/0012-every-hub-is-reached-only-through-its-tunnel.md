# Every Hub is reached only through its Tunnel

Supersedes ADR 0009, and amends ADR 0001, ADR 0004 and ADR 0011.

Every Hub is reached through a Cloudflare Tunnel in the Admin's own Cloudflare account, at home and away alike, at `hub.<domain>` and `<address>.<domain>`. First-run setup asks for the tunnel token before anything else, over plain HTTP at the Core's IP address and only from the home network; once setup finishes that door closes, and opens again only for Tunnel Repair: while the Tunnel has been down for a few minutes, and still only from the home network. The Hub has no certificate authority of its own: Cloudflare's edge ends HTTPS for every browser, and inside the Core, Apps and the Hub talk plain HTTP over Docker networks that never leave the machine, through a Caddy listener no Core publishes, where the Hub serves only its issuer: Apps' servers discover it there, at the Hub's own name, and the document they get keeps the one issuer while naming the endpoints a server calls at that internal address. The OpenID Connect issuer is always `https://hub.<domain>/oidc`, and moves only when an Admin moves the Hub to another domain, in settings or Tunnel Repair: every App then restarts with its new addresses, and earlier sessions and tokens stop being accepted.

We chose this over the Hub's own certificate authority because getting every phone, laptop and tablet to trust a home-made root was the hardest step of owning a Hub, and a browser warning on first contact taught Users to click through warnings. The cost is accepted on purpose: without the internet, or while Cloudflare is down, no device can reach the Hub, even at home; Cloudflare can see all traffic, not only traffic from away; and Cloudflare stops being an optional outside service (ADR 0004) and becomes a requirement.

## Considered Options

- **Keep the Hub's own certificate authority at home, with the tunnel optional** (ADR 0009). Rejected: every device needs the root installed, the most common place Admins got stuck.
- **Plain HTTP on the home network as a fallback.** Rejected: passwords and session cookies would cross Wi-Fi unencrypted, and App sign-in would break anyway, since the issuer is `https://hub.<domain>`.
- **Let's Encrypt certificates for home addresses through a DNS-01 challenge.** Rejected: the Hub would hold a Cloudflare API token with power over the Admin's whole DNS zone.
