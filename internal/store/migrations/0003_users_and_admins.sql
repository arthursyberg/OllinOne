-- Users and Admins (#10): invites, password resets, second factor, and
-- sessions a User can see and sign out.

-- Two-factor sign-in with an authenticator app (TOTP). The secret is kept
-- in the clear on the encrypted data disk; the Secrets module will add
-- encryption at rest. totp_pending_secret is an enrollment not yet
-- confirmed with a code; totp_last_step stops a code being used twice.
ALTER TABLE users
    ADD COLUMN totp_secret          text,
    ADD COLUMN totp_pending_secret  text,
    ADD COLUMN totp_last_step       bigint NOT NULL DEFAULT 0;

-- Sessions get an id a User can name to sign one out (the token itself is
-- never shown back), and what the User needs to recognise them.
ALTER TABLE sessions
    ADD COLUMN id            bigserial UNIQUE,
    ADD COLUMN user_agent    text NOT NULL DEFAULT '',
    ADD COLUMN last_seen_at  timestamptz NOT NULL DEFAULT now();

-- Invite links an Admin hands out. Tokens are stored only as hashes.
CREATE TABLE invites (
    id           bigserial PRIMARY KEY,
    token_hash   bytea NOT NULL UNIQUE,
    created_by   bigint REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);

-- Password reset links an Admin hands to a User (the Hub sends no email).
-- At most one per User: a new one replaces the old.
CREATE TABLE password_resets (
    user_id      bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    token_hash   bytea NOT NULL UNIQUE,
    created_by   bigint REFERENCES users (id) ON DELETE SET NULL,
    expires_at   timestamptz NOT NULL
);

-- Wrong second-factor codes are counted per User; after too many in a row
-- second-factor sign-in pauses for a few minutes, so six digits cannot be
-- guessed by someone who knows the password.
ALTER TABLE users
    ADD COLUMN second_factor_failures      integer NOT NULL DEFAULT 0,
    ADD COLUMN second_factor_locked_until  timestamptz;
