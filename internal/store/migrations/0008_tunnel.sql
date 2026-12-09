-- The table of the Tunnel's former, optional form is renamed (ADR 0012):
-- every Hub is now reached through it, so it cannot be off. First-run
-- setup saves it in steps: the token once it connects (domain still ''),
-- then the domain, then "verified" once a browser carried over by the
-- one-time setup link arrived through it. That browser holds the setup
-- claim, the only one that may create the first Admin. Hashes are
-- SHA-256; the token stays sealed under its earlier label,
-- "remote-access".
ALTER TABLE remote_access RENAME TO tunnel;
ALTER TABLE tunnel ADD COLUMN verified boolean NOT NULL DEFAULT false;
UPDATE tunnel SET verified = enabled;
ALTER TABLE tunnel DROP COLUMN enabled;
ALTER TABLE tunnel
    ADD COLUMN setup_token_hash       bytea,
    ADD COLUMN setup_token_expires_at timestamptz,
    ADD COLUMN claim_hash             bytea;
