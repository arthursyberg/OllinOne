-- A change of the Tunnel, from settings or Tunnel Repair, no longer waits
-- for its link here: a Hub that restarts gives it up, so it lives in the
-- Hub's memory and nothing of it is saved before it is verified.
ALTER TABLE tunnel
    DROP COLUMN change_token_sealed,
    DROP COLUMN change_tunnel_id,
    DROP COLUMN change_domain,
    DROP COLUMN change_link_hash,
    DROP COLUMN change_expires_at;
