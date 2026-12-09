# The Core installer

An Admin writes `ollinone-installer.iso` to a thumbstick, boots a machine
from it, and answers a few questions; the machine becomes a **Core** running
the **Hub**.

- `installer/` is the terminal installer (Go). It asks for the disk to erase,
  the network and the hostname, encrypts the data partition, copies the Core
  onto the disk, downloads the platform containers and shows the Hub's
  address with a QR code.
- `image/` builds the image: minimal Debian stable (x86-64, UEFI with Secure
  Boot) from a pinned snapshot, so the same commit gives the same image. It
  includes Debian's non-free firmware and CPU microcode (ADR 0004).
- `test/e2e/` installs the image unattended in QEMU with a virtual TPM and
  checks the result.

## Building

```sh
core/image/build-in-docker.sh out/                       # the Hub's platform, deploy/
core/image/build-in-docker.sh out/ core/test/e2e/platform-fixture
```

Needs Docker and network access to `snapshot.debian.org`. `SNAPSHOT` picks
the Debian snapshot (default in `image/build.sh`).

Each GitHub Release of this repo also carries `ollinone-installer.iso`,
built by the Release workflow with that Release's images pinned in
`/opt/ollinone/release.env`, so a Core installed from it starts on that
Release. A locally built image without a `release.env` in its platform dir
pulls `compose.yaml`'s default images instead.

Write it to a thumbstick with any image writer, or
`sudo dd if=out/ollinone-installer.iso of=/dev/sdX bs=4M status=progress`.

## What gets installed

| Partition | Size | Holds |
|---|---|---|
| EFI system | 512 MB | shim and GRUB (Secure Boot signed) |
| `ollinone-system` | 16 GB | Debian, not encrypted |
| `ollinone-data` | the rest | LUKS2, mounted at `/var/lib/ollinone`; Docker's storage (`/var/lib/docker`) is bound onto it |

The data partition has two keys: the TPM, bound to PCR 7 (the Secure Boot
state), so it unlocks by itself at boot; and a recovery key, written to
`/var/lib/ollinone/core/disk-recovery-key` (root:10001, 0640) for the Hub to
put in the Recovery Kit, typed at boot whenever the TPM will not unlock (after
a firmware or Secure Boot change, say). Secure Boot is optional, but with it
off the installer strongly recommends turning it on, since the TPM binding
only protects the data while it is on. Without a TPM the installer says so
and asks for a boot passphrase instead, which must then be typed at every
start.

SSH is on for repairs, key-only: an Admin pastes one public key in the Hub's
first-run setup (or later in its settings), and that key may log in as root,
from the home network only; passwords never can. The Hub writes the key to
`/var/lib/ollinone/ssh/authorized_keys`, the one Core directory it may write
(owned by the Hub's user, 10001), and sshd reads it from there as `nobody`.
Until a key is set nobody can log in. Docker's networks are kept to
172.16.0.0/12 (`/etc/docker/daemon.json`) and sshd refuses that range, so no
container, cloudflared included, can log in. Each Core generates its own host
keys at install.

The Hub's platform is `/opt/ollinone/compose.yaml` (the repo's
`deploy/compose.yaml` and `deploy/caddy/`), started at boot by `ollinone.service` with
`docker-compose --project-name ollinone up`. The installer writes
`/opt/ollinone/.env` with `OLLINONE_HUB_HOSTS` (`<hostname>.local` and the
machine's IP), `OLLINONE_CORE_DIR`, `OLLINONE_SSH_DIR` and a random
`OLLINONE_DB_PASSWORD`.

## Updates

Debian security updates install automatically through unattended-upgrades,
which restarts the machine at 04:00 when an update needs it.

Everything else is a **Release**: the Hub's, PostgreSQL's, Valkey's and
Caddy's images, pinned by digest, published by OllinOne as a small signed JSON
document. Every night between 02:00 and 02:45, and five minutes after
every start, `ollinone-update.timer` runs
`ollinone-update` (`updater/`, ADR 0008), which:

1. fetches the newest Release and its signature from `OLLINONE_RELEASE_URL`
   with a bare GET: no identifiers, no telemetry. It is the only time a Core
   contacts OllinOne;
2. ignores it unless the signature verifies with `OLLINONE_RELEASE_KEY`, the
   version is newer than the running one and has never been rolled back
   here, and every image is pinned by digest;
3. pulls the images, saves the Hub's database to
   `/var/lib/ollinone/update/hub-database.dump`, writes the Release's images
   to `/opt/ollinone/release.env` (which `ollinone.service` reads at boot)
   and swaps the containers with `docker-compose up --wait`;
4. if the containers are not healthy within five minutes, puts the previous
   `release.env` back, restores the saved database, starts the previous
   Release again and remembers not to try that version again.

Before swapping it marks the update as pending in the status file, so if
the Core loses power or shuts down mid-update, the run after the next start
finishes it: it checks the new Release's health again and rolls back if
needed, without saving the database again over the good copy.

It records the outcome in `/var/lib/ollinone/core/updates.json`, which the
Hub reads to show Admins the running Release and the update history, and to
raise an Alert for each rollback. `/etc/ollinone/update.env` holds the
release address (this repo's latest GitHub Release) and OllinOne's minisign
public key; while the key is empty the Core does not update itself and the
Hub says so.

To run a check by hand: `systemctl start ollinone-update.service`, then
`journalctl -u ollinone-update`.

A Release is published as `release.json`:

```json
{
  "release": "1.2.0",
  "notes": "What changed, for Admins.",
  "images": {
    "hub": "ghcr.io/…/hub@sha256:…",
    "postgres": "postgres:17-alpine@sha256:…",
    "caddy": "caddy:2.11.9-alpine@sha256:…",
    "valkey": "valkey/valkey:…@sha256:…"
  }
}
```

with `release.json.minisig` next to it: its minisign signature. OllinOne
publishes both as assets of the latest GitHub Release of this repo; see
`docs/RELEASING.md`. A service left out keeps its image from the compose
file. A Release must not move PostgreSQL to a new major version: that needs
a data migration the updater does not do.

## Unattended installs

The installer reads an answer file (see `test/e2e/answers.txt`) given with
`-answers`, or passed by QEMU as the firmware config item
`opt/ollinone/answers`. `erase` must repeat `disk`.

## Release check

Installing on a Dell OptiPlex is a manual check before each release: boot the
stick with Secure Boot and the TPM on, install, confirm the Hub's address
opens from a phone, then restart and confirm it comes back without a
passphrase.
