# App updates roll back by restoring a pre-update backup

An App update can change its App Data's shape (database migrations, new files), so going back to the earlier version without its data is unsafe. The Hub backs one App's App Data up just before updating it, and rolling the update back restores that backup and starts the earlier version on it, as one step. An update that fails its health check is rolled back the same way at once, so a failed update never leaves an App on half-migrated data.

The pre-update backup is a restic snapshot of that App alone, tagged apart from the nightly and on-demand backups so their 7/4/12 retention never prunes it; the Hub keeps only the newest one per App, since only the last update can be rolled back. The installed version's manifest is kept with the App's record, so the earlier version can be started again even after its Source has moved on.

Each App's App Data has a recorded data version (the highest `dataVersion` that ran on it, or the one a restore put back). The Hub refuses to run a version with a lower `dataVersion` on it, whether by install, update or restore.

## Consequences

- Rolling back loses what the App wrote since the update, and anything written during the few seconds between the backup and the App being stopped for the update.
- A rollback is only offered for the last update, and goes with the App's record when it is Uninstalled.
- Apps installed before the Hub kept manifests and data versions can be updated, but their first update cannot be rolled back, and no data version guards them until then.
