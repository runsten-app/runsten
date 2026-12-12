-- Idle time before a vehicle's sleep window opens (minutes), when the user raises it
-- above the source's default (3 minutes for a Tesla). NULL: the source's default.
ALTER TABLE vehicles
  ADD COLUMN idle_before_sleep_minutes integer CHECK (idle_before_sleep_minutes BETWEEN 3 AND 30);

DROP FUNCTION runsten_poll_targets();
CREATE FUNCTION runsten_poll_targets()
  RETURNS TABLE (account_id uuid, vehicle_id uuid, vin text, connection_id uuid, provider text, reauth_reason text,
                 api_key_set_at timestamptz, api_key_refused boolean, market_refused boolean,
                 credential_set_at timestamptz, credential_refused boolean, unshared boolean,
                 idle_before_sleep_minutes integer)
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public
  AS $$
    SELECT v.account_id, v.id, v.vin, c.id, c.provider, c.reauth_reason, c.api_key_set_at,
      c.api_key_refused_at IS NOT NULL, v.market_refused_at IS NOT NULL, c.credential_set_at,
      c.credential_refused_at IS NOT NULL, v.unshared_at IS NOT NULL, v.idle_before_sleep_minutes
    FROM vehicles v JOIN connections c ON c.account_id = v.account_id AND c.id = v.connection_id
    ORDER BY v.account_id, v.id
  $$;

REVOKE ALL ON FUNCTION runsten_poll_targets() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION runsten_poll_targets() TO runsten_app;
