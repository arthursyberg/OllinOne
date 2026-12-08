# Valkey serves Apps' Redis databases

Apps that need Redis get a logical database on one shared Valkey 9 server, with an ACL user that may use only that database (Valkey 9's `db=` selector). Redis 8 cannot hold a user to one database: any user can `SELECT` any other, so "own database plus own user" would isolate nothing. Valkey is the BSD-licensed fork of Redis, speaks the same protocol and works with the same clients, so App Authors still declare `engine: redis` and use their usual Redis library.

## Considered Options

- **Redis 8 with one key prefix per App.** Rejected: every App would have to prefix every key, `SCAN` still lists other Apps' keys, and many upstream apps cannot be made to prefix.
- **One Redis or Valkey container per App.** Rejected for now: more containers for the Hub to run and a few megabytes each, where one server with per-database users isolates as well. Worth revisiting if backing up and restoring one App's Redis data from the shared server proves awkward.
