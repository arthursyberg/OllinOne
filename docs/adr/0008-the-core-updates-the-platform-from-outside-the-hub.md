# The Core updates the platform from outside the Hub

The Hub cannot be trusted to replace itself: an update that breaks the Hub would also break the thing meant to roll it back. So platform updates run on the Core, outside every container: a small program, `ollinone-update` (`core/updater`), started each night by a systemd timer, drives the same Compose project that starts the platform at boot. It fetches the newest Release from OllinOne, applies it only if its minisign signature verifies with the release key the Core is configured with and every image is pinned by digest, saves the Hub's database, swaps the containers and waits for their health checks. If they are not healthy in time it restores the database, starts the previous Release again, and never retries that version. The Hub only reads the result, from a status file the Core shares with it read-only, to show Admins the running Release, the update history and an Alert for each rollback. The Hub still owns the Docker engine for Apps; the platform's own containers are the Core's.

## Considered Options

- **The Hub updates itself**, through the Docker socket and a helper container it starts. Rejected: the Hub's own failure is exactly the case that needs handling, and a helper started by the Hub is still started by the Hub.
- **Watchtower or a similar image watcher.** Rejected: it follows tags rather than signed, digest-pinned Releases, and has no rollback.
- **Restoring nothing on rollback** and requiring every Hub migration to be backward compatible. Rejected: a rule nobody can test is a rule that fails once; restoring the Hub's own database, which is small, makes rollback safe whatever the migration did. App databases are never touched by a platform update.
