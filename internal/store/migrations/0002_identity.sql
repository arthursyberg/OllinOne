-- Users, Admins and their sessions (Identity module).
CREATE TABLE users (
    id               bigserial PRIMARY KEY,
    username         text NOT NULL UNIQUE,
    password_hash    text NOT NULL,
    role             text NOT NULL CHECK (role IN ('admin', 'user')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    last_sign_in_at  timestamptz
);

-- Session tokens are stored only as SHA-256 hashes.
CREATE TABLE sessions (
    token_hash    bytea PRIMARY KEY,
    user_id       bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL
);
CREATE INDEX sessions_user_id ON sessions (user_id);

-- First-run setup in progress: the would-be first Admin, held until they
-- confirm their Recovery Kit. At most one row; a new start replaces it.
CREATE TABLE setup_pending (
    id                  boolean PRIMARY KEY DEFAULT true CHECK (id),
    username            text NOT NULL,
    password_hash       text NOT NULL,
    recovery_code_hash  bytea NOT NULL,
    token_hash          bytea NOT NULL,
    expires_at          timestamptz NOT NULL
);

-- The emergency Admin recovery code from the Recovery Kit (hash only).
CREATE TABLE admin_recovery_code (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    code_hash   bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
