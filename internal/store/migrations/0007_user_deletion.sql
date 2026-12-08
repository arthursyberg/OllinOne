-- User Deletion (#19): an Admin deletes a User, who is signed out
-- everywhere at once. For 24 hours an Admin may undo it; after that the
-- User's record goes and every App is sent a signed notice to erase
-- everything of theirs (ADR 0007).

-- A User being deleted keeps their record until the undo window ends, but
-- can no longer sign in.
ALTER TABLE users ADD COLUMN deleted_at timestamptz;

-- Every User Deletion, pending or done. Once erase_at has passed the
-- User's record is removed and erased_at set: from then on this row is
-- the deleted-User list, part of Hub state (and so of its backups), which
-- every restore replays. user_id is the User's OIDC subject, which Apps
-- know them by; it never names anyone else, because user ids are never
-- reused. The username is kept only for the undo window, so the Admin
-- knows whom they deleted, and goes with the rest of the User.
CREATE TABLE user_deletions (
    user_id     bigint PRIMARY KEY,
    username    text,
    deleted_by  bigint REFERENCES users (id) ON DELETE SET NULL,
    deleted_at  timestamptz NOT NULL DEFAULT now(),
    erase_at    timestamptz NOT NULL,
    erased_at   timestamptz
);
CREATE INDEX user_deletions_due ON user_deletions (erase_at) WHERE erased_at IS NULL;

-- The key the Hub signs notices to Apps with (Ed25519). Exactly one row,
-- made at first start; every App receives its public half at install.
-- Kept in the clear on the encrypted data disk, like the OIDC keys.
CREATE TABLE notice_key (
    id           boolean PRIMARY KEY DEFAULT true CHECK (id),
    private_key  bytea NOT NULL CHECK (length(private_key) = 64),
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- One User Deletion notice to one App, until the App acknowledges it.
-- app_id names an installed or Uninstalled App; there is no foreign key
-- because the notice outlives the App's record while it is Uninstalled,
-- and is only delivered once the App is installed again. A Purge removes
-- the App's notices along with its App Data.
CREATE TABLE notice_deliveries (
    user_id          bigint NOT NULL REFERENCES user_deletions (user_id) ON DELETE CASCADE,
    app_id           text NOT NULL,
    queued_at        timestamptz NOT NULL DEFAULT now(),
    attempts         integer NOT NULL DEFAULT 0,
    next_attempt_at  timestamptz NOT NULL DEFAULT now(),
    last_error       text,
    confirmed_at     timestamptz,
    PRIMARY KEY (user_id, app_id)
);
CREATE INDEX notice_deliveries_due ON notice_deliveries (next_attempt_at) WHERE confirmed_at IS NULL;

-- Where each installed App receives notices: the path its App Package
-- declares under notices.endpoint.
ALTER TABLE apps ADD COLUMN notice_endpoint text;
