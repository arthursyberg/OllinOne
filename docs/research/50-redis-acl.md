# Redis per-App isolation (ticket #11; backup #16)

Sources: redis.io/docs ACL page; valkey.io ACL docs (`db=` selector, Valkey 9.0+). Everything below **tested** in Docker with `redis:8.8.5-alpine` (`redis@sha256:32fb980644407920ae4a8879ae4a92146b118f8efe9f512647f6700bfca01ca4`) and `valkey/valkey:9.2.1-alpine3.24` (`valkey/valkey@sha256:89a978dab433c98ba6dfcd06cb94a8adb57ccc465306d35e4e03bd3ce5083b66`).

## The problem (confirmed)

Redis 8.8.5 ACLs have **no database restriction**: `ACL SETUSER x db=1` → `ERR … Syntax error`. A user can `SELECT` any index; only key patterns (`~prefix:*`) restrict. So "logical DB + ACL user" in Redis gives zero isolation by itself.

## Option A (recommended): Valkey 9.x with `db=` ACL – matches the spec literally

Valkey 9 (BSD-licensed Redis fork, wire-compatible, same clients) adds database selectors. Verified behaviour for
`ACL SETUSER app_<id> reset on ><pw> ~* resetchannels resetdbs db=<n> +@all -@dangerous +flushdb`:

| command as app user | result |
|---|---|
| `SELECT 0` / any other db (incl. default 0 on connect!) | `NOPERM No permissions to access database` |
| `SELECT <n>`, SET/GET, SCAN in own db, FLUSHDB | OK |
| `MOVE k 2`, `COPY a b DB 2`, `SWAPDB`, `FLUSHALL` | NOPERM |
| `KEYS` | NOPERM (in @dangerous) – fine; SCAN is allowed |
| `INFO keyspace` (if `+info` granted) | leaks other DBs' key counts → don't grant `+info` |

- Multiple dbs: `db=3,4`; `alldbs` / `resetdbs` exist.
- App connection string: `redis://app_<id>:<pw>@redis:6379/<n>` – **the client must select db n on connect** (connecting lands on db 0 which is denied, but only commands fail, AUTH works). Nearly all clients support the `/n` path.
- Server config: `--databases 1024` (default 16 → max 16 Apps). DB index allocation tracked by the Data Provisioner; index is App Data (kept across Uninstall, freed on Purge).
- Persist ACLs: Hub re-applies all users at start (source of truth = Hub DB) – simpler than `aclfile` + `ACL SAVE`. Disable/lock the `default` user: `ACL SETUSER default on ><hubpw>` (or `off` and create a `hub` admin user) – the official image's default user is `nopass` with `+@all`!
- Image: `valkey/valkey:9.2.1-alpine3.24` (pin by digest).

## Option B: Redis 8 + key-prefix ACL (if we must stay on Redis)

`ACL SETUSER app1 on >pw resetkeys ~app1:* resetchannels &app1:* -@all +@read +@write +@string +@hash +@list +@set +@sortedset +@stream +@pubsub +@transaction +@connection +@scripting -@dangerous -scan -randomkey -select`
Observed leaks to close: **`SCAN 0` returned other Apps' key names** (`app2:secret`), `RANDOMKEY` returned a key, `INFO keyspace` shows counts. `KEYS`, `FLUSHDB`, cross-prefix `GET`, `EVAL` touching other keys → NOPERM (good).
Cost: every App must prefix every key with `<appid>:` (env `REDIS_KEY_PREFIX`) – an App contract burden many upstream apps can't meet, and SCAN-using apps break. Not recommended.

## Option C: one Redis/Valkey container per App

Strongest isolation, RDB lives in the App's App Data (per-App backup/restore trivial), no ACL juggling. Cost: ~5–10 MB RAM per App, Hub manages more containers, deviates from the spec's "shared server". Worth considering if per-App Redis restore (below) is too awkward.

## Gotchas common to A/B

- **Pub/Sub is global, not per-DB.** Channel permissions (`&pattern`) are the only isolation. With `&*` any App can eavesdrop/inject on others' channels. Default `resetchannels`; if an App declares it needs pub/sub, grant `&<appid>:*` and tell App Authors to prefix channels. (Keyspace notifications `__keyspace@<n>__:` are per-db named – grant `&__keyspace@<n>__:*` if needed.)
- **Per-App backup/restore of a shared instance**: `BGSAVE`/RDB is whole-instance; you can't restore one DB from it natively. Per-App: Hub iterates `SCAN` on db n with `DUMP key` + `PTTL key`, writes `{key, ttl, payload}` records to `appdata/<app>/.backup/redis.dump`; restore = `FLUSHDB` then `RESTORE key ttl payload REPLACE`. Works on Redis and Valkey (DUMP payload restorable on same or newer server version). Whole-Hub restore can use the RDB. Do the Hub-side dump with the admin user.
- Purge: `SELECT n; FLUSHDB; ACL DELUSER app_<id>`; Uninstall: `ACL SETUSER app_<id> off` (keep data) + kill clients `CLIENT KILL USER app_<id>`.
- User Deletion / restriction doesn't touch Redis.
- Max memory: set `maxmemory` + `noeviction` (or per-App quotas aren't possible in a shared instance).

## Go client

`github.com/redis/go-redis/v9`: latest v9.24.1 needs **go 1.26**; **v9.22.0 is the last with `go 1.24`** → pin v9.22.0 (or bump Go). Works with Valkey. ACL via raw commands:
```go
rdb := redis.NewClient(&redis.Options{Addr: "redis:6379", Username: "hub", Password: hubPW})
err := rdb.Do(ctx, "ACL", "SETUSER", "app_"+id, "reset", "on", ">"+pw, "~*", "resetchannels",
    "resetdbs", fmt.Sprintf("db=%d", n), "+@all", "-@dangerous", "+flushdb").Err()
```
(`>pw` passed as one argument – no shell quoting issues via Do.)
