# A whole-Hub restore restarts the Hub

Amended by ADR 0012: the Hub has no certificate authority any more, so a restore no longer brings one back, and the consequence about Caddy's certificates no longer applies.

Amended for the Tunnel (spec #55, issue #60): a restore is chosen at `https://hub.<domain>` once first-run setup has set up the Tunnel, and the restored Hub keeps that Tunnel, its token and domain, in place of the backup's: the plan carries them across the restart, the Hub puts them back right after the restored database, before anything reads the domain, and every App is rebuilt at that domain's addresses.

Restoring a whole Hub onto a fresh Core replaces the Hub's own state: its database, the key that seals its secrets and the backup key. Every module of a running Hub has already read some of that state (the secrets key, the certificate authority, the OIDC signing keys, the notices key, the Tunnel's domain), so swapping it in place would mean teaching each module to reload. Instead first-run setup only checks the destination and the key and saves a plan beside the Hub's keys, then the Hub exits and Docker starts it again. At that start, before anything opens the database, the Hub loads the backup's dump into a database of its own and only then puts it in place of the fresh one, followed by the keys. Every module then starts on the restored state as it would after any restart. Once they are up, and before the Hub reports itself healthy, the Hub makes every App's databases and volumes again, restores each App's App Data and recreates installed Apps' containers from the packages it kept.

## Consequences

- A failure before the fresh database is replaced leaves the fresh Hub as it was, with the reason shown in first-run setup. A failure after that stops the Hub, and the next start tries again from the plan, so the Hub never runs on half its state.
- The plan holds the destination's password or secret key, and the tunnel token, until the restore ends, in the `hub-secrets` volume next to the keys. They cannot be sealed, since the key that seals secrets is replaced halfway.
- An App that cannot be brought back (an image that can no longer be pulled, say) does not stop the others: it is a `restore_failed` Alert, cleared by a later restore of that App.
- Caddy keeps the intermediate certificate and the certificates it issued under the CA's name in its config, so that name now carries the root's fingerprint: a restored root gets new certificates instead of ones issued under the fresh Core's root.
- Restoring a whole Hub is offered only while setup is open, from the home network, like creating the first Admin.
