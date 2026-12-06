-- The accounts that turned the addresses of their positions off: none of their positions
-- is sent to the reverse geocoder. On by default where the instance has one; a row here
-- is the account's objection. Turning them off deletes the account's addresses; back on,
-- its positions are asked for again, as new ones.
CREATE TABLE address_opt_outs (
  account_id uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
  set_at     timestamptz NOT NULL,
  PRIMARY KEY (account_id)
);

ALTER TABLE address_opt_outs ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON address_opt_outs TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());

GRANT SELECT, INSERT, DELETE ON address_opt_outs TO runsten_app;

-- The claim passes over the cells of an account that turned the addresses off: the
-- turning off deletes them, and a read racing it may have asked for one again.
CREATE OR REPLACE FUNCTION runsten_claim_geocoding(at timestamptz, lease interval, max_attempts integer)
  RETURNS TABLE (account_id uuid, lat_e4 integer, lon_e4 integer)
  LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = public
  AS $$
    UPDATE geocoded_positions g SET claimed_at = at, attempts = g.attempts + 1
    FROM (
      SELECT p.account_id, p.lat_e4, p.lon_e4 FROM geocoded_positions p
      WHERE p.resolved_at IS NULL AND p.attempts < max_attempts
        AND (p.claimed_at IS NULL OR p.claimed_at <= at - lease)
        AND NOT EXISTS (SELECT FROM address_opt_outs o WHERE o.account_id = p.account_id)
      ORDER BY p.requested_at, p.account_id, p.lat_e4, p.lon_e4
      LIMIT 1
      FOR UPDATE OF p SKIP LOCKED
    ) c
    WHERE (g.account_id, g.lat_e4, g.lon_e4) = (c.account_id, c.lat_e4, c.lon_e4)
    RETURNING g.account_id, g.lat_e4, g.lon_e4
  $$;
