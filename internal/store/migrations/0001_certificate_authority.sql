-- The Hub's own certificate authority for home-network HTTPS. Exactly one
-- row. The key is protected by the encrypted data disk; the Secrets module
-- will add encryption at rest.
CREATE TABLE certificate_authority (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    cert_pem    text NOT NULL,
    key_pem     text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
