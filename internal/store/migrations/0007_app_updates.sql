-- App updates (#18).

-- The installed version's manifest, as YAML, so the Hub can compare a new
-- version with it and go back to it. Null for Apps installed before the
-- Hub kept it.
ALTER TABLE apps ADD COLUMN manifest text;

-- The data version of each App's App Data: the highest dataVersion of any
-- App version that ran on it, or the one a restore put back. Part of App
-- Data: it outlives the App's installation and goes with a Purge. The Hub
-- refuses to run an App version with a lower dataVersion on it.
CREATE TABLE app_data_versions (
    app_id        text PRIMARY KEY,
    data_version  integer NOT NULL CHECK (data_version >= 1)
);

-- The last update of each installed App, which a rollback undoes: the
-- version it replaced and the backup taken just before. Goes with the
-- App's record, and once rolled back.
CREATE TABLE app_updates (
    app_id            text PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
    previous_version  text NOT NULL,
    previous_manifest text NOT NULL,
    backup_id         text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now()
);
