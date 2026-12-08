-- Remote access through Cloudflare Tunnel: one row at most. The tunnel
-- token is sealed with the Hub's secrets key (label "remote-access"), like
-- Apps' secrets. Turning remote access off keeps the domain and token, so
-- turning it on again needs nothing pasted.
CREATE TABLE remote_access (
    singleton    boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    domain       text NOT NULL,
    tunnel_id    text NOT NULL,
    token_sealed bytea NOT NULL,
    enabled      boolean NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
