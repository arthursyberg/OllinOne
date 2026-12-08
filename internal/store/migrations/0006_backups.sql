-- Nightly backups (#16).

-- That an Admin saved the backup key in their Recovery Kit: a hash of the
-- key they confirmed, so a Hub whose key changed asks again. One row.
CREATE TABLE backup_key_saved (
    id        boolean PRIMARY KEY DEFAULT true CHECK (id),
    key_hash  bytea NOT NULL,
    saved_at  timestamptz NOT NULL DEFAULT now()
);

-- How backups to each repository went: the last success and the last
-- failure, for the Alerts "backup failed" and "no backup for over a day".
-- since is when the Hub started backing up there, so a new Hub is not
-- overdue before its first night.
CREATE TABLE backup_status (
    repository       text PRIMARY KEY,
    since            timestamptz NOT NULL DEFAULT now(),
    last_success_at  timestamptz,
    last_failure_at  timestamptz,
    last_error       text
);
