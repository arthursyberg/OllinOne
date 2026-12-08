# Each Backup Destination gets its own restic run

A nightly backup goes to the Hub's disk, an external drive or network share, and an S3-compatible bucket. restic could take the snapshot once, on the Hub's disk, and `restic copy` it to the others. Instead the Hub stages the database dumps once and then runs `restic backup` of the same staged tree and file volumes against each destination in turn, each a repository of its own encrypted with the same backup key. A copy depends on the Hub's disk: if that repository is damaged, the offsite copies stop too, which is when they matter most. Separate runs let each destination succeed or fail on its own, with its own Alert, its own retention and its own weekly Test Restore.

## Consequences

- App files are read once per destination, so a later destination's snapshot may hold a file written after an earlier one's. The databases and secrets come from the same staged dumps everywhere, so each snapshot is consistent in itself.
- Snapshot ids differ between destinations. Restoring an App still uses the Hub's disk; restoring from another destination is the whole-Hub restore's job.
- A drive or share is mounted by Docker only for the length of each restic run (a volume made and removed around it), so it can be unplugged between backups. An SMB password is passed in that volume's options, so Docker holds it while the volume exists.
- The backup runner joins Docker's default bridge network only for a bucket; for every other destination it has no network.
- restic retries a destination that refuses it (wrong key, missing bucket) for many minutes, so testing a destination before saving it gives up after 90 seconds and shows restic's last complaint.
