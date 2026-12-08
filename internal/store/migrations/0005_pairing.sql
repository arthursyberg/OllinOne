-- Pairing (#20): a User connects a phone's Sister App to one App by
-- scanning a QR code the Hub shows.

-- The Sister App an installed App's package declares ({"id", "stores"}),
-- or NULL for an App without one. Only an App with one offers Pairing.
ALTER TABLE apps ADD COLUMN sister_app jsonb;

-- Phones connected by Pairing: one row per Sister App signed in as a User
-- for one App. A device belongs to the App's installation, like its sign-in
-- client: it goes with the App's record, and with the User.
CREATE TABLE devices (
    id            bigserial PRIMARY KEY,
    user_id       bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    app_id        text NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    name          text NOT NULL,
    connected_at  timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX devices_user ON devices (user_id);

-- One-time Pairing codes (hash only), bound to a User and an App. A User
-- has at most one live code per App: asking again replaces it.
CREATE TABLE pairing_codes (
    code_hash   bytea PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    app_id      text NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    UNIQUE (user_id, app_id)
);

-- A Sister App's tokens are the App's tokens (client_id is the App's id,
-- so the App can introspect them) bound to the device they were issued
-- to. Disconnecting the device deletes its row and, with it, every token
-- it holds.
ALTER TABLE oidc_refresh_tokens ADD COLUMN device_id bigint REFERENCES devices (id) ON DELETE CASCADE;
ALTER TABLE oidc_access_tokens ADD COLUMN device_id bigint REFERENCES devices (id) ON DELETE CASCADE;
