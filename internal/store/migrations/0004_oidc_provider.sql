-- The Hub's OpenID Connect Provider (#9): every installed App is a client,
-- and Users reach Apps already signed in.

-- The keys the Provider signs ID tokens with (RS256) and encrypts opaque
-- access tokens and codes with. Exactly one row, made at first start. Kept
-- in the clear on the encrypted data disk; the Secrets module will add
-- encryption at rest.
CREATE TABLE oidc_keys (
    id               boolean PRIMARY KEY DEFAULT true CHECK (id),
    signing_key_id   text NOT NULL,
    signing_key_pem  text NOT NULL,
    crypto_key       bytea NOT NULL CHECK (length(crypto_key) = 32),
    created_at       timestamptz NOT NULL DEFAULT now()
);

-- One client per installed App, registered at install; its id is the
-- App's id. It belongs to the App's installation, not its App Data:
-- removing the App's record removes the client and every token issued to
-- it. Secrets are kept only as SHA-256 hashes.
CREATE TABLE oidc_clients (
    id             text PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
    secret_hash    bytea NOT NULL,
    redirect_uris  text[] NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now()
);

-- A sign-in an App asked for, waiting for the User to be known (user_id)
-- and then for the App to exchange its code (stored as a hash).
-- browser_hash binds it to the browser that started it: only that browser
-- may approve it, so a sign-in link cannot be handed to someone else.
CREATE TABLE oidc_auth_requests (
    id              text PRIMARY KEY,
    client_id       text NOT NULL REFERENCES oidc_clients (id) ON DELETE CASCADE,
    redirect_uri    text NOT NULL,
    scopes          text[] NOT NULL,
    state           text NOT NULL,
    nonce           text NOT NULL,
    response_mode   text NOT NULL,
    code_challenge  text NOT NULL,
    browser_hash    bytea,
    user_id         bigint REFERENCES users (id) ON DELETE CASCADE,
    auth_time       timestamptz,
    code_hash       bytea UNIQUE,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);

-- Refresh tokens (hash only), rotated at every use.
CREATE TABLE oidc_refresh_tokens (
    id          text PRIMARY KEY,
    token_hash  bytea NOT NULL UNIQUE,
    client_id   text NOT NULL REFERENCES oidc_clients (id) ON DELETE CASCADE,
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scopes      text[] NOT NULL,
    audience    text[] NOT NULL,
    amr         text[] NOT NULL,
    auth_time   timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL
);

-- Access tokens are opaque: the token names a row here, so deleting the
-- row revokes it at once.
CREATE TABLE oidc_access_tokens (
    id                text PRIMARY KEY,
    client_id         text NOT NULL REFERENCES oidc_clients (id) ON DELETE CASCADE,
    user_id           bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    refresh_token_id  text REFERENCES oidc_refresh_tokens (id) ON DELETE CASCADE,
    scopes            text[] NOT NULL,
    audience          text[] NOT NULL,
    expires_at        timestamptz NOT NULL
);
CREATE INDEX oidc_access_tokens_user ON oidc_access_tokens (user_id, client_id);
