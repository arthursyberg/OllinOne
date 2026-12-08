# Backups capture each App's Redis database on its own

The spec has Redis captured "by its snapshot". Valkey's snapshot (an RDB file from `BGSAVE`) holds every App's databases at once, and one App's database cannot be restored from it without touching the others. So a backup writes each App's Redis database on its own, key by key with `DUMP` and `PTTL`, into that App's part of the snapshot, before the files are read; a restore empties the App's database and loads the keys back with `RESTORE`. This keeps single-App restore possible on the shared server (ADR 0008).

## Consequences

- A database copied key by key while its App runs is not one instant, as an RDB file would be: a key written during the copy may or may not be in it. Apps keep running during backups, which already makes PostgreSQL dumps and files slightly apart in time; Redis holds caches and queues for most Apps, where this is acceptable.
- If that proves too loose for some App, the fallback is the one ADR 0008 names: one Valkey per App, whose RDB file is that App's alone.
