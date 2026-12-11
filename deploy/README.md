# Running the platform

One command starts the Hub, its PostgreSQL and Caddy (from the repo root):

```sh
docker compose -f deploy/compose.yaml up -d --build
```

Then open `http://<this machine's address>` from the home network: first-run
setup asks for the tunnel token and domain, then carries you to
`https://hub.<domain>` to create the first Admin (see **The Tunnel** below).

## How the pieces fit

- **Caddy** is the only container with a published port: 80, the Core's own
  address, for first-run setup. It serves plain HTTP only and ends HTTPS
  nowhere: Cloudflare's edge ends it for every browser (ADR 0012). It
  starts from `caddy/boot.json`, which only opens its admin API on a Unix
  socket in the `caddy-admin` volume that only the Hub and Caddy mount.
  (Caddy joins every App's network, and its admin API has no
  authentication, so it must not listen on a network.) Everything else
  (its servers and routes) is pushed by the Hub through Caddy's admin API (`POST /load` with the full config, built from Hub state)
  on every Hub start and whenever an App is installed.
- **Apps** are started by the Hub through the Docker socket, which is mounted
  into the Hub. Each App gets its own network, joined by its containers,
  Caddy and PostgreSQL, and is served at `https://<app>.<domain>` through the
  Tunnel. Inside the Core, the Hub reaches every App (health checks, Notices),
  and Apps' servers reach the Hub's issuer, over plain HTTP at Caddy's
  `http://caddy:8082`, which is never published: an App reaches it at
  `http://<the Hub's own name>:8082`, and each App at its home address
  `<app>.<OLLINONE_APP_DOMAIN>`.
  Docker objects the Hub creates are named after the Compose project and
  labelled `ollinone.instance=<project>` and `ollinone.app=<App id>`. Docker
  copies an image's labels onto its containers, so the Hub blanks an App
  image's `com.docker.compose.*` and `ollinone.*` labels, and never takes a
  container labelled `ollinone.app` for one of the platform's.
- **PostgreSQL** holds the Hub's own state and, in databases of their own,
  every App's. It joins every App's network so Apps reach their own
  databases; only the Hub's role may open the Hub's database, and only over
  the socket the two share.
  Migrations in `internal/store/migrations` run on Hub start.
- **Backups** are restic snapshots, encrypted with the backup encryption key from
  the Recovery Kit (kept next to the secrets key in the `hub-secrets` volume),
  written to the `<project>-backups` volume on the Hub's disk. Each night the
  Hub dumps every App's PostgreSQL databases (with `pg_dump`, run inside the
  PostgreSQL container) and Redis databases into the `backup-staging` volume,
  then runs restic in a short-lived container without network that also
  mounts every App's file-storage volume, so databases, files and secrets are
  one snapshot. The Hub's own database and secrets key go in it too.
  Retention keeps 7 daily, 4 weekly and 12 monthly snapshots. With the key, the
  repository opens with plain restic (`restic -r <path> snapshots`).
- **Backup Destinations** off the machine are added in the Hub (Backups):
  an external drive or network share, and an S3-compatible bucket. Each is
  its own restic repository with the same key, and each nightly backup runs
  restic once per destination (see
  `docs/adr/0010-each-backup-destination-gets-its-own-restic-run.md`). A
  drive (found by its label in `/dev/disk/by-label`), an NFS or SMB share,
  or a folder in `OLLINONE_BACKUP_HOST_FOLDERS` is mounted by Docker into a
  volume made for each restic run and removed after it; restic writes to
  `ollinone-backups/` there. A bucket is reached over Docker's default
  bridge network, the only time the backup runner has a network. The SMB
  password and the bucket's secret key are sealed with the Hub's secrets key
  in its database. After the nightly backup, each destination not tested for
  `OLLINONE_BACKUP_TEST_EVERY` gets `restic check` and a test restore of a
  sampled App from its latest backup: its dumps load into a scratch database,
  its secrets open, and its files restore into a scratch volume that restic
  verifies.
- **Restoring a whole Hub** onto a fresh Core is offered in first-run setup,
  in place of creating the first Admin: with the backup encryption key from
  the Recovery Kit and the drive, share or bucket the Hub backed up to, the
  Hub restarts, loads the latest backup's state (database, secrets key,
  backup key) before anything reads it, then makes every App's databases and
  volumes again, restores their App Data and starts the installed Apps (see
  `docs/adr/0011-a-whole-hub-restore-restarts-the-hub.md`).

## Settings

Set these in the environment of `docker compose` (or a `.env` file next to
`compose.yaml`).

| Variable | Default | Meaning |
|---|---|---|
| `OLLINONE_HUB_HOSTS` | `hub.home.arpa` | Comma-separated names or IP addresses of the Hub inside the Core. Its first name is the one Apps' servers reach the Hub's issuer by. |
| `OLLINONE_HOME_NETWORKS` | *(see below)* | Comma-separated CIDRs counted as the home network. |
| `OLLINONE_DB_PASSWORD` | `hub` | Password of the Hub's PostgreSQL user. The Hub signs in over a Unix socket only it shares with PostgreSQL; `postgres/pg_hba.conf` refuses this user over the network, which every App can reach. |
| `OLLINONE_HTTP_PUBLISH` | `80:80` | Docker port publishing for Caddy's Core address. |
| `OLLINONE_HUB_IMAGE` | `ollinone/hub:dev` | Hub image to run. |
| `OLLINONE_POSTGRES_IMAGE` / `OLLINONE_VALKEY_IMAGE` / `OLLINONE_CADDY_IMAGE` | see `compose.yaml` | PostgreSQL, Valkey and Caddy images to run. On a Core, these and `OLLINONE_HUB_IMAGE` come from the running Release (see `core/README.md`). |
| `OLLINONE_APP_DOMAIN` | first name in `OLLINONE_HUB_HOSTS` | Apps' home addresses inside the Core are `<app>.<domain>`; browsers reach Apps at `<app>.<the Tunnel's domain>`. |
| `OLLINONE_OFFICIAL_SOURCE` / `OLLINONE_COMMUNITY_SOURCE` | OllinOne's fixed addresses (see `internal/sources`) | Git URLs of the Sources the Shop lists; `off` leaves one out. A path on the Hub's disk must be a bare repository. |
| `OLLINONE_SOURCES_REFRESH_INTERVAL` | `1h` | How often the Hub fetches both Sources again, so new Apps and versions appear on their own. An App installed from the Community Source switches to the Official Source once promoted there, keeping its App Data. |
| `OLLINONE_APP_START_TIMEOUT` | `3m` | How long a new App may take to pass its health check before its install is rolled back. |
| `OLLINONE_CHECK_INTERVAL` | `30s` | How often the Hub checks each App's health and the data disk's free space. An App that fails three checks in a row raises an Alert. |
| `OLLINONE_DISK_ALERT_PERCENT` | `90` | How full the disk holding App Data may get before the Hub raises an Alert. |
| `OLLINONE_DOCKER_GID` | `999` | Group id that owns the Docker socket; the Hub joins it to start Apps. |
| `OLLINONE_DOCKER_SOCKET` | `/var/run/docker.sock` | The Docker socket on the machine. |
| `OLLINONE_CLOUDFLARED_IMAGE` | a pinned `cloudflare/cloudflared` | The cloudflared image the Hub runs for the Tunnel. |
| `OLLINONE_TUNNEL_CHECK_TIMEOUT` | `30s` | How long a new Cloudflare Tunnel may take to connect before the Hub gives up and saves nothing. |
| `OLLINONE_SETUP_TOKEN_LIFETIME` | `10m` | How long the one-time link that carries the Admin's browser from the Core's address to `https://hub.<domain>` works during first-run setup, and how long a change of token or domain, from settings or Tunnel Repair, waits for a browser to reach the Hub before everything goes back. |
| `OLLINONE_TUNNEL_REPAIR_AFTER` | `5m` | How long the Tunnel must stay disconnected before the Hub raises an Alert and offers Tunnel Repair at the Core's own address, on the home network. |
| `OLLINONE_BACKUP_AT` | `02:30` | Time of day (HH:MM, in `TZ`) of the nightly backup. |
| `OLLINONE_BACKUP_MAX_AGE` | `24h` | How long the Hub may go without a successful backup before it raises an Alert. |
| `OLLINONE_USER_DELETION_GRACE` | `24h` | How long an Admin may undo a User Deletion before the User is erased and every App is told to erase their data. Keep it at 24h on a real Hub; tests shorten it. |
| `OLLINONE_NOTICE_RETRY_MIN` | `30s` | How long the Hub waits before sending an App a notice it did not acknowledge again; the wait doubles at each failure, up to an hour. |
| `OLLINONE_BACKUP_MAX_AGE` | `24h` | How long the Hub may go without a successful backup to a destination before it raises an Alert. |
| `OLLINONE_BACKUP_TEST_EVERY` | `168h` | How often each Backup Destination is checked and test-restored from, after the nightly backup. |
| `OLLINONE_BACKUP_HOST_FOLDERS` | `/media,/mnt` | Comma-separated folders of the machine in which an Admin may pick a folder (where a drive or share is already mounted) as a Backup Destination. |
| `TZ` | *(UTC)* | The Hub's time zone, such as `America/Chicago`, for the nightly backup's time. |
| `OLLINONE_CORE_DIR` | *(empty volume)* | Folder the Core installer leaves files in for the Hub, mounted read-only. If it holds `disk-recovery-key`, first-run setup adds that key to the Recovery Kit. A Core sets it to `/var/lib/ollinone/core`. |
| `OLLINONE_SSH_DIR` | *(empty volume)* | The one Core folder the Hub may write: it keeps the SSH key for repairs there as `authorized_keys`, which the Core's sshd reads. A Core sets it to `/var/lib/ollinone/ssh`; elsewhere nothing reads it. |
| `OLLINONE_SSH_SETUP_WINDOW` | `1h` | How long after the first Admin is created first-run setup still offers its optional SSH key step, which needs no second factor. Afterwards the key is set in settings. |

The Hub process itself also reads `OLLINONE_DATABASE_URL`, `OLLINONE_LISTEN`,
`OLLINONE_CADDY_ADMIN`, `OLLINONE_CADDY_INTERNAL`, `OLLINONE_INSTANCE`,
`OLLINONE_TRUSTED_PROXIES`,
`OLLINONE_SOURCES_CACHE`, `OLLINONE_DATA_DISK_PATH`, `OLLINONE_DISK_RECOVERY_KEY_FILE`,
`OLLINONE_BACKUP_KEY_FILE` and `OLLINONE_BACKUP_STAGING_DIR`, which
`compose.yaml` sets or defaults, and `OLLINONE_UPDATE_STATUS_FILE`
(default `/run/ollinone/core/updates.json`, the Core's update status) (see `cmd/hub/config.go`).
The Hub and Caddy have health checks. The Hub is healthy once it has
configured Caddy and reaches its database (`GET /api/v1/health` answers 200);
a Core rolls back an update whose containers do not get healthy.

## The Tunnel

Every device reaches the Hub through its Tunnel (ADR 0012): a tunnel the
Admin creates in their own Cloudflare account, at their own domain. First-run
setup starts at the Core's own address over plain HTTP (Caddy's port 80),
from the home network only: the Admin pastes the tunnel token, types the
domain, adds the two routes the Hub shows, and follows a one-time link to
`https://hub.<domain>`, which proves the routes work. There they create the
first Admin; from then on the Core's address only sends browsers to
`https://hub.<domain>`. Caddy tells the Hub which door each request came
in by (`X-Ollinone-Door`: `core`, `tunnel` or `internal`).

The Hub runs cloudflared itself, as a container named `<project>-cloudflared`
on the platform's `hub` network (`OLLINONE_PLATFORM_NETWORK`, set by
`compose.yaml`), labelled `ollinone.instance=<project>`. It connects out to
Cloudflare and needs no published port. Cloudflare sends every request for
`hub.<domain>` and `*.<domain>` to Caddy's plain-HTTP server for the tunnel,
`http://caddy:8081`, which is never published. Nothing turns the Tunnel
off. Remove the cloudflared container before `docker compose down`, or the
network cannot be removed.

## The home network

The Tunnel steps of first-run setup, at the Core's own address, are only
reachable from the home network, and only until the first Admin exists.
Requests through the Tunnel are never from the home network. A request is from the home network when its client
address is in one of these ranges (unless `OLLINONE_HOME_NETWORKS` replaces
them):

- loopback: `127.0.0.0/8`, `::1/128`
- private: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, IPv6 unique local `fc00::/7`
- link-local: `169.254.0.0/16`, `fe80::/10`

Carrier-grade NAT (`100.64.0.0/10`, also used by VPN overlays) is not home by
default; add it if your home network uses it. The client address is the one
Caddy reports in `X-Forwarded-For`, believed only from the hosts in
`OLLINONE_TRUSTED_PROXIES` (Caddy); a client cannot claim an address. Requests
that came through Cloudflare Tunnel (they carry `Cf-Connecting-Ip`) are never
from the home network, even though the tunnel connects from a private address.
