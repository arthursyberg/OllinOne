# restic – Backup module (tickets #16, #17, #18, #23)

Sources: restic docs (restic.readthedocs.io: 030_preparing_a_new_repo, 040_backup, 060_forget, 045_working_with_repos, 075_scripting), `restic --help`.
Everything below was **run** with `restic/restic:0.20.0` (`restic/restic@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a`, restic 0.20.0) against `rclone serve s3` and postgres:16.16 in Docker.

## How to run it

Run restic as a short-lived container per job from the Hub via the Docker SDK (the spec's "backup runner"), or ship the static restic binary inside the Hub image (simpler; one less container; `COPY --from=restic/restic:0.20.0 /usr/bin/restic /usr/bin/restic`). Always use `--json` and parse; never scrape text.

## Environment

```
RESTIC_REPOSITORY=/backups/hub                    # local (Hub disk)
RESTIC_REPOSITORY=/mnt/external/ollinone          # external drive / mounted share
RESTIC_REPOSITORY=s3:https://s3.us-west-004.backblazeb2.com/<bucket>/ollinone   # S3-compatible
RESTIC_PASSWORD_FILE=/run/secrets/backup-key       # Recovery Kit backup key (prefer _FILE over env)
RESTIC_HOST=ollinone                               # IMPORTANT, see gotchas
AWS_ACCESS_KEY_ID=… AWS_SECRET_ACCESS_KEY=…        # S3 creds (Hub secrets)
AWS_DEFAULT_REGION=…                               # optional; some providers need it
RESTIC_CACHE_DIR=/var/cache/restic                 # persistent cache, speeds up S3 a lot
```
Path-style vs virtual-host: `-o s3.bucket-lookup=path` (or `dns`, default `auto`) for odd S3 servers.

## Commands (verified)

```sh
restic init                                    # once per repository; same password for all 3 repos (spec)
#   restic init --from-repo <repo1> --copy-chunker-params  # lets `restic copy` dedupe between repos (optional)
restic cat config --json                       # cheap "does repo exist & is password right" probe → exit 0/10/12

# PostgreSQL from stdin (one file per snapshot!)
pg_dump -Fc -U app app_db | restic backup --stdin --stdin-filename apps/<app>/postgres/<db>.dump --tag app=<app> --json
# Better: restic runs the dumper and refuses the snapshot if it exits non-zero
restic backup --stdin-from-command --stdin-filename apps/<app>/db.dump --tag app=<app> -- pg_dump -Fc -h postgres -U … db

restic backup /var/lib/ollinone/appdata /var/lib/ollinone/hubstate --tag nightly --json
restic snapshots --json [--tag app=files]
restic forget --keep-daily 7 --keep-weekly 4 --keep-monthly 12 --prune --group-by host,tags --json
restic check                                   # structure; weekly add --read-data-subset=10% (or 1/7 rotating)
restic restore <snapshotID|latest> --target /scratch [--include /path] [--tag app=x]
restic dump latest apps/files/postgres.dump --tag app=files | pg_restore -d scratch   # verified → data came back (42)
restic copy --from-repo <primary> <snapshotIDs>   # alternative to running backup 3×
restic unlock                                  # stale locks after crash
```

## Exit codes (verified 0.20.0) – drive alerts from these

| code | meaning |
|---|---|
| 0 | ok |
| 1 | fatal (incl. `--stdin-from-command` child exit≠0 → **no snapshot**) |
| 3 | snapshot created but incomplete (e.g. empty stdin) – **a snapshot was still written** |
| 10 | repository does not exist |
| 11 | failed to lock |
| 12 | wrong password |
| 130 | interrupted |

## Design recommendation for "one consistent point in time" (#16)

Rather than N `--stdin` snapshots (one per DB, each a separate snapshot with separate time), do:
1. Quiesce nothing; for each App: `pg_dump -Fc` each DB to `appdata/<app>/.backup/postgres/<db>.dump` (pg_dump is itself a consistent MVCC snapshot); Redis: `BGSAVE`/copy `dump.rdb` (see 50-redis-acl.md) into `.backup/redis/`; Hub's own DB likewise.
2. One `restic backup` of the whole tree (App Data incl. kept data of Uninstalled Apps + Hub state + dumps) with `--tag nightly`.
3. Per-App restore = `restic restore <id> --include /var/lib/ollinone/appdata/<app>` then `pg_restore --clean` from the restored dump.
4. Back up to each configured repository (run backup against each, or backup once + `restic copy` to the others; copy needs chunker params shared via `init --copy-chunker-params` to dedupe).
Cost: dumps take disk space temporarily (delete after backup). Benefit: one snapshot ID per night → "databases, files and secrets match each other".

Pre-update backup (#18): same, but `--tag preupdate --tag app=<id>` and only that App's paths. Retention `--group-by host,tags` keeps preupdate snapshots in their own group – or exclude them from forget with `--keep-tag preupdate` (then prune them separately, e.g. keep last 3).

Weekly test restore (#17): `restic restore latest --include <sampled app> --target /scratch/<rand>`, `pg_restore` into a scratch database on the shared PostgreSQL (`createdb scratch_<rand>`), run a sanity query, drop it, delete the scratch dir.

## Gotchas (all observed)

- **Set `--host`/`RESTIC_HOST`.** Default host = container hostname = random container ID → every run is its own `forget` group and retention never prunes anything.
- `--stdin` with failing producer: empty stdin → exit 3 **and** an empty snapshot is saved; partial output from a producer that dies mid-way → restic exits 0 with a truncated dump. Use `--stdin-from-command` (requires pg_dump in the restic container/Hub image) or dump to files first and check pg_dump's exit code.
- pg_dump client major version must be ≥ server major version.
- Retention 7/4/12 needs `--group-by` that matches how you tag; mixing nightly and per-App snapshots in one group distorts the count.
- `forget --prune` and `check` take an exclusive lock; never run concurrently with backup on the same repo → one job queue per repository in the Hub.
- Locks left behind after a crash → `restic unlock` (removes only stale locks) before each scheduled job.
- Bucket creation: `restic init` created a missing bucket on rclone; on B2/AWS the key may lack CreateBucket → require the Admin to create the bucket; test destination = `restic cat config` (exit 10 → offer init) + a tiny write.
- Restic password = backup key in Recovery Kit; losing it = data unrecoverable (restic prints that on init).
- 0.20.0 binary built with Go 1.27; irrelevant (we exec it).

## S3-compatible server for tests

- **MinIO images are gone**: `minio/minio` and `quay.io/minio/minio` both fail to pull here (MinIO stopped publishing community images in late 2025). Don't use MinIO.
- **`rclone/rclone` – `rclone serve s3`** (verified, rclone v1.76.0; `rclone/rclone@sha256:7cbeec24a44f206067597c0368be4de90ae19a64d5113c7d1938bd737a81e466` was `latest` on 2026-12-08 – pin a version tag in code):
  ```sh
  docker run -d --network <testnet> --network-alias s3 rclone/rclone:<ver> \
      serve s3 --auth-key testkey,testsecret123 --addr :9000 /data
  # repository: s3:http://s3:9000/<bucket>/<path>  (bucket = top-level dir; restic init created it)
  ```
  Path-style by default, plain HTTP, tiny, starts in <1 s. Good enough for restic.
- Alternatives: `versity/versitygw:v1.12.0` (`versitygw --access K --secret S posix /data`, pulled OK, not exercised), `dxflrs/garage:v2.6.0` (needs layout/key setup – heavier), SeaweedFS.
