-- Tunnel Repair (and, later, a token or domain change from settings)
-- replaces the Tunnel's token, and maybe its domain, once it is set up.
-- Nothing replaces the saved token until the new tunnel connects and a
-- browser follows the one-time link to https://hub.<domain> through it:
-- until then the new token, tunnel id and domain wait here, with the
-- link's hash (SHA-256) and when the change is given up.
ALTER TABLE tunnel
    ADD COLUMN change_token_sealed bytea,
    ADD COLUMN change_tunnel_id    text,
    ADD COLUMN change_domain       text,
    ADD COLUMN change_link_hash    bytea,
    ADD COLUMN change_expires_at   timestamptz;

-- Wrong recovery codes typed into Tunnel Repair, counted so someone on
-- the home network cannot keep guessing: too many in a row pause it.
ALTER TABLE admin_recovery_code
    ADD COLUMN failures     integer NOT NULL DEFAULT 0,
    ADD COLUMN locked_until timestamptz;
