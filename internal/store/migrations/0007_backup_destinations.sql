-- Backups off the machine, and test restores (#17).

-- The Backup Destinations an Admin added besides the Hub's disk: at most
-- one external drive or network share ("external") and one S3-compatible
-- bucket ("bucket"). settings holds what the Admin typed, less secrets;
-- secret holds the password or secret access key, sealed with the Hub's
-- secrets key for the label "hub:backup-destination:<name>".
CREATE TABLE backup_destinations (
    name      text PRIMARY KEY CHECK (name IN ('external', 'bucket')),
    kind      text NOT NULL,
    settings  jsonb NOT NULL,
    secret    bytea,
    added_at  timestamptz NOT NULL DEFAULT now()
);

-- How each destination's last integrity check and test restore went.
ALTER TABLE backup_status
    ADD COLUMN last_test_at        timestamptz,
    ADD COLUMN last_test_app       text,
    ADD COLUMN last_test_error     text;
