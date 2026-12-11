# App Package format

An App Package is a folder holding `ollinone.yaml`, the manifest, plus the icon and screenshots it names. Its container images live in a registry and are named in the manifest by digest. [`pkg/apppackage/testdata/valid`](../pkg/apppackage/testdata/valid/ollinone.yaml) is a complete example, and [The manifest](#the-manifest) lists every field.

## Security rules

The Hub does not guard an App's pages. Through the Tunnel every App is on the public internet, and every request to its address reaches it, whether or not anyone is signed in. So every App must:

1. **Check sign-in itself, on every route** except the health check, the sign-in routes, the notice endpoint and anything you mean the whole internet to see. Anyone can read the health check's answer, so leave out versions, error details and anything about Users.
2. **Verify the signature of every notice.** Anyone can send a request to the notice endpoint, through the Tunnel or from another App. The Hub's signature is the only thing that tells a real notice from a forged one that would erase a User's data; see [Notices](#notices-and-user-deletion).
3. **End its own sessions when the Hub refuses the User.** The Hub cannot end a session the App keeps, such as a cookie, so a deleted or restricted User stays in the App until the App ends it; see [Sessions and signing out](#sessions-and-signing-out).

## The manifest

Required fields are required of every App, even one that stores nothing. Those inside an optional list or block, such as `settings` or `sisterApp`, are required only where it is used.

| Field | Required | Rules |
|---|---|---|
| `id` | Yes | Reverse-domain form in lower case, such as `org.example.notes`: letters, digits and hyphens, in two or more parts joined by dots. It starts with a letter, no part starts with a hyphen, and it is at most 253 characters long. Never change it: App Data follows it, so a new `id` is a new App with no data. Nothing checks that you own the domain. |
| `name`, `author`, `description` | Yes | Any text |
| `version` | Yes | A semantic version, such as `1.2.0` |
| `license` | Yes | An OSI-approved SPDX identifier, such as `MIT`, or several joined with `AND` or `OR`. `WITH` after a license adds an exception to it. |
| `icon` | Yes | Path of a `.png` or `.svg` file in the package, relative to the package's folder, such as `icon.png`: no `/` or `./` in front, and no `..`. The checker goes by the file's extension, not its contents. The Hub serves at most 10 MB of it. |
| `screenshots` | No | List of paths of `.png`, `.jpg`, `.jpeg` or `.webp` files; paths, extensions and the 10 MB limit work as for `icon` |
| `category` | Yes | Any text. The Shop's filter lists every category in use, ignoring case and spaces around it, so use one other Apps already have if it fits. |
| `changes` | No | What is new in this version; see [Updates](#updates) |
| `dataVersion` | Yes | A whole number, 1 or more; see [Data version](#data-version). An App that stores nothing writes `1`. |
| `images` | Yes | At least one, with exactly one marked `web: true` |
| `images[].name` | Yes | Lower-case letters, digits and hyphens, at most 63, starting with a letter; each name once. Not `postgres` or `redis` if `needs.databases` asks for that engine: the App reaches its databases at that name. |
| `images[].image` | Yes | Pinned by digest, as `name@sha256:<64 hex digits>`; see [Images](#images) |
| `images[].web` | On one image | `true` on the image that answers at the App's address |
| `images[].mounts` | No | List of `storage`, the name of an area in `needs.storage`, and `path`, an absolute path in the container; see [File storage](#file-storage) |
| `web.address` | Yes | One DNS name: lower-case letters, digits and hyphens, at most 63, with no hyphen first or last. Not `hub`. A Sister App must not work the App's address out from it: the Hub [tells phones the address](#sister-apps-and-pairing). Change it in an update only if you must: the Hub follows, but Users' bookmarks, their sessions in the App in a browser and sign-ins to the App under way stay behind at the old address, and phones cannot reach the App until their next token refresh. See [Address and sandbox](#address-and-sandbox). |
| `web.port` | Yes | The port the web image listens on, 1 to 65535 |
| `web.healthCheck` | Yes | A path starting with `/` |
| `needs.databases` | No | List of `name` and `engine`, which is `postgres` or `redis`; see [Databases](#databases) |
| `needs.storage`, `needs.secrets` | No | Lists of `name` |
| `needs.databases[].name`, `needs.storage[].name`, `needs.secrets[].name` | Yes | Lower-case letters, digits and hyphens, starting with a letter; each name once in its list |
| `settings` | No | What the Admin fills in at install; see [Settings](#settings) |
| `settings[].key` | Yes | Upper-case letters, digits and underscores, starting with a letter; each key once. Not starting with `OLLINONE_`, which the Hub keeps for its own variables, and not `PATH`, `HOME`, `HOSTNAME`, `USER`, `PWD`, `SHELL`, `TERM` or `LANG`. |
| `settings[].label` | Yes | Any text |
| `settings[].type` | Yes | `string`, `number`, `boolean` or `secret` |
| `settings[].default` | No | A value of the setting's type; none for a `secret` |
| `settings[].required` | No | `true` if the App cannot run without it |
| `oidc.redirectPaths` | Yes | At least one path starting with `/`; see [Signing Users in](#signing-users-in) |
| `notices.endpoint` | Yes | A path starting with `/`; see [Notices](#notices-and-user-deletion) |
| `sisterApp` | No | Only for an App with a phone app; see [Sister Apps and Pairing](#sister-apps-and-pairing) |
| `sisterApp.id` | Yes | The same form as `id`, without its length limit, such as `org.example.notes.mobile`. It decides [where the Hub sends the User back](#sister-apps-and-pairing) after signing in on a phone, so do not change it once the Sister App is out: copies already on phones could no longer sign in. |
| `sisterApp.stores` | Yes | `appStore`, `playStore` or both, each an `https://` link |

### Images

The Hub downloads images without signing in to any registry, so each must be public. GitHub's registry (`ghcr.io`) makes a new package private: make it public before you publish the App Package, or the install fails.

A Core is an x86-64 machine, so build every image for `linux/amd64`. An image for several platforms works if that is one of them.

## Checks

One checker, `apppackage.Check`, decides whether a package is accepted. It is meant to be run by the Hub at install and by the Community Source on every submission; App Authors run it locally with `ollinone-package-check`. A package is refused when:

- the manifest is not valid YAML, has a field the format does not know, or breaks a rule in [the table above](#the-manifest);
- the icon or a screenshot it names is not in the package;
- a container asks to be privileged (`privileged`), for a network of its choice (`network`), or for a host mount (`hostPath`).

A package that passes can still fail to install. The checker does not download images, so it accepts a made-up digest, a private image or one built for another kind of machine. It does not open store links either.

## Sources

A Source is a Git repository with one App Package per folder under `apps/`:

```
apps/
  notes/
    ollinone.yaml
    icon.png
    screenshots/list.png
```

The Hub clones the default branch of each Source and lists every package whose manifest it can read. The checker runs again at install, so a package that is listed can still be refused.

## What an installed App gets

At install the Hub runs the checker, asks the Admin for the App's settings, creates what the App needs, and starts its containers.

Every container receives these environment variables. In them, `<NAME>` is a name from the manifest in upper case, with `-` turned into `_`:

| Variable | Value |
|---|---|
| `OLLINONE_APP_URL` | The App's address under the Admin's domain, such as `https://notes.example.com`, where every browser reaches it through the Tunnel |
| `OLLINONE_POSTGRES_<NAME>_URL` | A `postgres://` URL for the `postgres` database named `<name>` in `needs.databases` |
| `OLLINONE_POSTGRES_<NAME>_HOST`, `_PORT`, `_DATABASE`, `_USER`, `_PASSWORD` | The same connection details, one by one |
| `OLLINONE_OIDC_ISSUER` | The Hub's OpenID Connect issuer, always `https://hub.<the Admin's domain>/oidc`, such as `https://hub.example.com/oidc` |
| `OLLINONE_OIDC_CLIENT_ID`, `OLLINONE_OIDC_CLIENT_SECRET` | The App's client, registered at install |
| `OLLINONE_OIDC_DISCOVERY_URL` | Where the App's server discovers the issuer inside the Core, over plain HTTP, such as `http://hub.home.arpa:8082/oidc/.well-known/openid-configuration` |
| `OLLINONE_NOTICE_KEY` | The public key (Ed25519, base64) the Hub signs notices with; see [Notices](#notices-and-user-deletion) |
| `OLLINONE_REDIS_<NAME>_URL` | A `redis://user:password@redis:6379/<n>` URL for the `redis` database named `<name>` |
| `OLLINONE_REDIS_<NAME>_HOST`, `_PORT`, `_DATABASE`, `_USER`, `_PASSWORD` | The same connection details, one by one; `_DATABASE` is the database's number |
| `OLLINONE_SECRET_<NAME>` | The secret named `<name>` in `needs.secrets`: 64 random hexadecimal digits |
| Each setting's `key` | What the Admin filled in, or the setting's default |

The Hub generates every password and secret, and keeps them encrypted in its database with a key it holds outside it. They are App Data: installing the App again, after an Uninstall that kept its App Data, gives it the same ones.

### Uninstall and reinstall

Uninstalling an App removes its containers, route, settings and sign-in client, and keeps its App Data: databases, file storage and secrets. While it is Uninstalled its database users cannot sign in. Installing the same App again (same `id`) hands it the same databases, files and secrets, so an App must start cleanly on data it, or an older version of it, wrote before: run schema migrations at start, and do not assume an empty database means a first start. Settings are asked for again. An Admin can Purge kept App Data at Uninstall or later, which destroys it for good; the next install then starts empty.

### Databases

The App's credentials open only its own databases. It owns its PostgreSQL databases and may create any tables it likes.

Redis databases are served by Valkey 9 (see [ADR 0008](adr/0008-valkey-serves-apps-redis-databases.md)), which works with any Redis client. Each is a numbered logical database on a server Apps share, and the App's user may use that database and no other, so:

- Select the database when connecting. Most clients do this from the number at the end of the URL. A connection starts on database 0, which the App may not use, so a client that ignores the number gets `NOPERM` errors.
- Commands that reach beyond one database are refused: `FLUSHALL`, `MOVE`, `SWAPDB`, `KEYS`, `CONFIG`, `DEBUG` and the rest of Redis's `@dangerous` group. Use `SCAN` instead of `KEYS`; `FLUSHDB` is allowed.
- Publish/subscribe channels, function libraries and the script cache are shared by every database, so the App may use no channel, no `FUNCTION` or `FCALL`, and not `SCRIPT FLUSH`. `EVAL`, `EVALSHA` and `SCRIPT LOAD` work, within the App's own database.
- Apps share the server's memory, 512 MB unless the Hub is set up otherwise, and it never evicts keys: a write that would need more memory fails instead.

### File storage

Each area in `needs.storage` is a file-storage area the Hub keeps as App Data, in a Docker volume. An image mounts it with `mounts`, at an absolute `path`; several images may mount the same area. It is the only writable place in a container besides `/tmp` and `/run`.

A new area starts as a copy of what the image holds at `path`, owner and permissions included. Containers run as the image's own user, so create that folder in the image, owned by that user, or the App cannot write there:

```dockerfile
COPY --chown=65534:65534 empty-folder /var/lib/notes/uploads
```

### Settings

Each entry in `settings` is a field the Admin fills in at install. `type` is one of:

| Type | The App receives |
|---|---|
| `string` | The text as typed |
| `number` | The number written out in full, such as `25` or `12.5` |
| `boolean` | `true` or `false` |
| `secret` | The text as typed. The Hub keeps it encrypted and never shows it again. |

A setting left empty takes its `default`. One with no default is refused when `required: true`, and otherwise not set at all.

## Signing Users in

Apps never keep their own logins: every App signs Users in through the Hub's OpenID Connect Provider, and a User signed in at the Hub signs in to the App without typing anything. At install the Hub registers a client for the App, allowed to send Users back only to `https://<the App's address><path>` for each path in `oidc.redirectPaths`, and hands the App the variables above. The client goes when the App does.

Every browser reaches the Hub and every App through the Tunnel, at `https://hub.<the Admin's domain>` and `https://<address>.<the Admin's domain>`; the Hub's issuer is `https://hub.<the Admin's domain>/oidc`. When the Hub's domain changes, the Hub changes the App's addresses without a reinstall: it recreates the App's containers with the new `OLLINONE_APP_URL`, `OLLINONE_OIDC_ISSUER` and `OLLINONE_OIDC_DISCOVERY_URL`. Its App Data, secrets and client secret stay as they were. So read these variables at start, never store them, and build every address from `OLLINONE_APP_URL`. Requests through the tunnel reach the App over plain HTTP with `X-Forwarded-Proto: https`.

- Use the authorization code flow with PKCE (`S256`). Requests without PKCE, with the `plain` method, or for any other flow are refused. Only `response_mode=query` is offered.
- Authenticate to the token endpoint with the client secret, by HTTP Basic or in the form body.
- Scopes: `openid`; `profile` adds `preferred_username` (and `name`), the User's Hub username; `offline_access` adds a refresh token, which rotates at every use and lasts 30 days from the last use.
- The subject (`sub`) is the User's stable id on this Hub. Keep the User's data under it, not under the username, which someone else may get once the User is deleted. The id and the username are all the Hub tells an App about a User: there is no email address, and nothing says whether they are an Admin.
- Access tokens are opaque and last 15 minutes; use them at the userinfo endpoint. ID tokens are signed RS256 and carry the profile claims.
- Discover the issuer at the first sign-in, not at start, and keep the health check independent of it. The Hub may not be answering yet when the App's containers start, as after the machine restarts, and an App that exits because of that is restarted, only to exit again, until the Hub answers. During an install or update, a single exit is enough to [fail it](#limits).
- Discover everything from `$OLLINONE_OIDC_DISCOVERY_URL` (with `zitadel/oidc`, `rp.WithCustomDiscoveryUrl`), keeping `$OLLINONE_OIDC_ISSUER` as the issuer: the document there names the issuer `https://hub.<the Admin's domain>/oidc`, and the authorization and end-session endpoints browsers open under it, but the endpoints the App's server calls (token, userinfo, introspection, revocation and keys) at the Hub's address inside the Core. The App's server so reaches the Hub over plain HTTP on Docker networks that never leave the machine, with no certificate to trust, and tokens it receives still name the one issuer.

The fixture App's [`signin.go`](../test/fixtures/apps/notes/signin.go) shows signing in with the `zitadel/oidc` relying party. It is a test App, not a model for the rest: it never renews or ends a session, and most of its other routes check nobody's sign-in.

### Sessions and signing out

The session an App keeps once a User has signed in, such as a cookie, is the App's own. When an Admin deletes the User or restricts them out of the App, the tokens the App holds for them stop working at once, but its session goes on until the App ends it. So tie each session to its tokens:

- Ask for `offline_access` at sign-in, and keep the refresh token on the App's server, with the session.
- When the access token has run out, after 15 minutes, get new tokens with the refresh token before serving the session's next request. This happens between the App's server and the Hub; the User notices nothing.
- If the token endpoint answers with the error `invalid_grant`, the Hub did not accept the refresh token: end the session and have the User sign in again. Nearly always this means the Hub refuses the User, or the token has expired or was already used; now and then the cause is a fault in the Hub, which gives the same error. A User who may still use the App can simply sign in again. Go by the `error` in the answer, not the HTTP status. Any other error, or no answer, says nothing about the User: try again.
- Run one renewal at a time for each session, and keep only the newest refresh token. Each works once, so a second renewal with the same token is refused. If the Hub's answer gets lost on the way, the old token may already be used up and the App never got the new one: the next renewal is then refused, and the User has to sign in again.

Signing out of the Hub does not sign a User out of any App, and signing out of an App does not sign them out of the Hub. When a User signs out of the App, end its session first, then do one of these:

- **To sign out this browser only**, have the App's server revoke the session's refresh token at the revocation endpoint, with the App's client id and secret.
- **To sign out every browser**, send this one to the end-session endpoint with `id_token_hint`, the User's last ID token (an expired one will do), and `post_logout_redirect_uri`, which must be exactly `$OLLINONE_APP_URL/`, with the slash. The Hub ends every token the App's server got by signing the User in, so their sessions in other browsers end at the next renewal. Their phones stay connected.

Either way, show the User a page that says they are signed out of the App and still signed in to the Hub, with a button to sign in again. Do not go straight to sign-in from there, or from `/`, where the end-session endpoint returns them: still signed in at the Hub, they would be back in the App at once.

## Sister Apps and Pairing

An App may ship a phone app, its Sister App, declared under `sisterApp` in [the manifest](#the-manifest). The Hub then shows "Connect phone" on the App. A Sister App connects by Pairing and no other way: the User signs in on the Hub's own page, with ordinary OpenID Connect, and the Sister App never sees the password ([ADR 0014](adr/0014-sister-apps-sign-in-at-the-hub.md)). Never build a phone login of your own.

1. **Learn the Hub's address.** "Connect phone" shows a QR code holding `ollinone://pair?hub=<the Hub's address>&app=<the App's id>`, and the address in plain text. The User scans the code from inside the Sister App, or types the address. The code is not secret, never runs out, and is the same for every User.
2. **Open the Hub's sign-in page.** The Sister App is the public OpenID Connect client `phone:<the App's id>`, with no secret. Discover the issuer, `<the Hub's address>/oidc`, as usual, and start the authorization code flow in the system's browser sheet with:

   | Parameter | Value |
   |---|---|
   | `client_id` | `phone:<the App's id>` |
   | `redirect_uri` | `<sisterApp.id>:/signed-in`, such as `org.example.notes.mobile:/signed-in`. The Hub accepts no other |
   | `scope` | `openid profile offline_access`. A sign-in without `offline_access` is refused |
   | `code_challenge_method` | `S256`. PKCE is required, and no other method is accepted |
   | `device_name` | The phone's name, 1 to 100 characters, none of them a control character such as a line break. This one is the Hub's own, so pass it as an extra parameter |

   Register `sisterApp.id` as a link scheme of the Sister App, so the phone opens it at the return address. It does not have to match the Sister App's id in the stores.
3. **The User signs in and agrees.** They use their usual password and two-factor code, unless the phone's browser is already signed in to the Hub. The Hub then always asks whether to sign in to the App on this phone, naming the User, who can agree, use another account, or cancel.
4. **Trade the code for tokens.** The Hub sends the User back to the return address with a code, which works once, and only with the PKCE verifier it was asked for with. Trade it at the issuer's token endpoint for an access token, an ID token and a refresh token. The phone now shows under the User's connected phones.
5. **Find the App.** The ID token carries the claim `app_url`, the App's address, such as `https://notes.example.com`. Call the App there, and nowhere else. It comes with the first sign-in and every refresh: replace the address you stored with it each time. An update of the App may change its address, and another App may then take the old one, so a Sister App that keeps calling it would hand that App its access tokens.
6. **Call the App's server** with `Authorization: Bearer <access token>`. The App checks the token at the issuer's introspection endpoint with its own client id and secret: the answer is active only for a live token issued for this App, and its `client_id` is `phone:<the App's id>` for one its Sister App holds. The fixture App's `/phone/me` in [`signin.go`](../test/fixtures/apps/notes/signin.go) does this.
7. **Stay signed in.** Access tokens last 15 minutes. Get new ones from the token endpoint with `grant_type=refresh_token`, `refresh_token` and `client_id`. The refresh token rotates at every use and lasts 30 days from the last use; keep only the newest.
8. **Sign out** by revoking the refresh token at the issuer's revocation endpoint, which disconnects the phone. The phone's browser stays signed in to the Hub, as after signing in to any App, so tell the User.

Rules for every Sister App:

- Open the sign-in page in the system's browser sheet, where the User can see the address. Never use a web view inside the app: it could read the password, and it would make a forged QR code harder to spot.
- Scan from inside the app. Every Sister App shares `ollinone://`, so the phone's own camera may open the wrong one.
- Check that `app` in the code is your own App.
- Show the Hub's address before opening the sign-in page.

Restricting a User out of the App stops their phone's tokens at once, as it does the App's. The User sees their phones under "Your security", and they or an Admin may disconnect one; its tokens stop working at once. A User signing out of the App in a browser does not disconnect their phones. Uninstalling the App disconnects every phone connected to it.

On a phone that is disconnected or goes unused for 30 days, the User must sign in again. So must they in these cases:

- the answer to its token refresh is lost, since the old refresh token is already used up;
- the Hub moves to another domain, which ends every token and changes the addresses the phone knows. The User first scans the new code or types the new address.

App store reviewers can sign in only by Pairing too. Give them the address of a Hub they can reach, to type into the Sister App, and the username and password of a User there without two-factor sign-in. They need no second screen. You can also send them the QR code, which never runs out.

## Notices and User Deletion

The Hub tells Apps about events in the Hub by notices, sent to the path the App declares as `notices.endpoint`. The only notice so far is User Deletion ([ADR 0007](adr/0007-user-deletion-is-broadcast-to-every-app.md)).

When an Admin deletes a User, the User is signed out of the Hub at once, and every token Apps and phones hold for them stops working. Sessions Apps keep themselves go on until each App [ends its own](#sessions-and-signing-out). An Admin may undo it for 24 hours. After that, the Hub sends every App a notice, and the App must erase everything of that User's, except items they shared with others, which stay, credited to "deleted user". Erase nothing before the notice arrives.

Every App must have a notice endpoint. One that stores nothing about Users still verifies each notice, and then simply answers `2xx`.

A notice is `POST <notices.endpoint>` at the App's web container, over plain HTTP from inside the Core, with a JSON body:

```json
{"id": "user.deleted/42", "type": "user.deleted", "app": "org.example.notes", "subject": "42",
 "deletedAt": "2026-12-08T04:49:37Z", "sentAt": "2026-12-09T04:49:40Z"}
```

`subject` is the deleted User's `sub`, as the App knows them from sign-in.

The Hub sends the notice through Caddy, the Core's web server, to the App's **home address**: the App's name inside the Core, made of its `web.address` and the Hub's own name there, such as `notes.hub.home.arpa`. Caddy is on every App's network, and on port 8082 it passes each request to the App whose home address is in the `Host` header. Other Apps can send requests to the endpoint that way too, and anyone on the internet can through the Tunnel; the path is no secret. Before acting on a notice, the App must check that:

- the `OllinOne-Signature` header is a valid Ed25519 signature (base64) of the exact request body, under the public key the App receives at install in `OLLINONE_NOTICE_KEY` (base64); and
- `app` is the App's own id (its `OLLINONE_OIDC_CLIENT_ID`).

Answer `2xx` once the User is erased; anything else, or no answer [in time](#limits), and the Hub tries again later, waiting longer each time, until the App confirms. Admins see which Apps have confirmed each deletion. Answer `2xx` to a notice `type` you do not know, so the Hub stops sending it.

The same notice can arrive more than once: after a lost answer, and whenever the App's App Data is restored from a backup, which may predate the deletion. Erasing a User who is already gone must succeed. An App that is Uninstalled when a User is erased gets the notice when it is installed again, before the Hub marks it running; if it does not confirm, the install fails.

The fixture App's [`notices.go`](../test/fixtures/apps/notes/notices.go) shows `POST /ollinone/notices` in full; its other routes are for tests only.

## Address and sandbox

The App picks its address with `web.address`, one DNS name such as `notes`, and is served at `https://<address>.<the Admin's domain>` through the Tunnel: on a Hub at `hub.example.com`, `notes` is served at `https://notes.example.com`. The Tunnel serves the Hub itself at `hub.<the Admin's domain>`. The Hub refuses to install an App whose address another installed App already has. Cloudflare's edge ends HTTPS, and Caddy forwards plain HTTP to the web image on `web.port`. The install succeeds once `web.healthCheck` answers 2xx at the App's [home address](#notices-and-user-deletion), where the Hub calls it over plain HTTP through Caddy.

Containers run in a sandbox, so build images for it:

- They run as the image's own user, with every Linux capability dropped and no way to gain privileges. Listen on a port above 1023.
- The root file system is read-only. `/tmp` and `/run` are small writable folders in memory, and programs cannot be run from them.
- No port is published on the machine. The App's containers share a network of their own, with Caddy and the database servers it needs (`postgres` and `redis`); each container is reachable there by its `name` from the manifest. Other Apps and the Hub are not on it, so they cannot connect to these containers directly, but they can reach the web image [through Caddy](#notices-and-user-deletion). The network has internet access.

### Limits

| What | Limit |
|---|---|
| First health check passed, at install and after an update | Within 3 minutes. The install or update fails at once if a container stops before that, even if it would start again. |
| Answer to a health check | 5 seconds |
| Failed health checks before the Hub raises an Alert | 3 in a row, about 30 seconds apart |
| `/tmp` | 64 MB per container |
| `/run` | 16 MB per container |
| Processes and threads | 1,024 per container |
| Stopping, after `SIGTERM` | 10 seconds, then the container is killed. An Uninstall kills it without `SIGTERM`. |
| Answer to a notice | 30 seconds |

## Data version

`dataVersion` numbers the shape of the App's App Data. Raise it whenever a version changes how data is stored; never lower it. The Hub refuses to run a version on App Data written by a version with a higher data version: installing an older version over kept App Data, updating to it, or restoring a backup of newer data under it. `apppackage.CheckUpgrade`, or `ollinone-package-check -previous OLD NEW`, refuses an update that lowers it.

## Updates

Publish a new version by replacing the package in the Source with one that has the same `id` and a higher `version` (a semantic version, compared by its precedence rules). Say what changed in `changes`, a few lines of plain text the Admin reads before deciding to update:

```yaml
version: 1.3.0
changes: Notes can be pinned to the top. Fixes slow search with many notes.
```

A Hub offers the new version to its Admins and updates only when one approves it. An App installed from the Official Source is only offered versions the Official Source lists, so a new version waits for review there. To update, the Hub:

1. backs the App's App Data up;
2. stops the App's containers and starts the new version's on the same App Data, with the same secrets and the settings the Admin filled in at install (a new setting takes its default; a new `required` setting without one cannot be added in an update);
3. waits until it passes its health check, within the same [limits](#limits) as at install. If it does not, the Hub restores the backup and starts the earlier version again.

The Admin can later roll the update back the same way, which also rolls App Data back to the moment before the update. So run schema migrations at start, as for a reinstall, and raise `dataVersion` when they change the data's shape.

## Running the checker

```sh
go run ./cmd/ollinone-package-check path/to/package
go run ./cmd/ollinone-package-check -previous path/to/1.2.0 path/to/1.3.0
```

CI builds the binary for Linux, macOS and Windows on every change to the checker.

The list of OSI-approved licenses is generated from the SPDX License List with `go generate ./pkg/apppackage`.
