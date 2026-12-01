-- The collector's sender of the webhooks (ADR 0056 §3, §6).
--
-- failing_since: the first failed attempt to the address since its last success, its
-- enabling or its URL's change; the address is disabled (failing) once it has failed
-- every attempt for days.
ALTER TABLE webhook_endpoints ADD COLUMN failing_since timestamptz;

-- The enabled addresses that have a delivery due, across the accounts, for the sender:
-- identifiers only, the longest due first. It claims and reads each delivery within its
-- account. The accounts and the addresses skipped are those withheld and those an
-- attempt is under way to.
CREATE FUNCTION runsten_webhooks_due(at timestamptz, skip_accounts uuid[], skip_endpoints uuid[], max integer)
  RETURNS TABLE (account_id uuid, endpoint_id uuid)
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public
  AS $$
    SELECT d.account_id, d.endpoint_id
    FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
    WHERE d.next_attempt_at <= at AND e.disabled_at IS NULL
      AND d.account_id <> ALL (skip_accounts) AND d.endpoint_id <> ALL (skip_endpoints)
    GROUP BY d.account_id, d.endpoint_id
    ORDER BY min(d.next_attempt_at), d.endpoint_id
    LIMIT max
  $$;
REVOKE ALL ON FUNCTION runsten_webhooks_due(timestamptz, uuid[], uuid[], integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION runsten_webhooks_due(timestamptz, uuid[], uuid[], integer) TO runsten_app;

-- Abandons the deliveries still pending that were queued before queued_before: held
-- (their account withheld, their address disabled by the user) past their calendar.
CREATE FUNCTION runsten_abandon_webhook_deliveries(queued_before timestamptz, at timestamptz)
  RETURNS integer
  LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = public
  AS $$
    WITH gone AS (
      UPDATE webhook_deliveries SET abandoned_at = at, next_attempt_at = NULL
      WHERE next_attempt_at IS NOT NULL AND created_at < queued_before RETURNING 1)
    SELECT count(*)::integer FROM gone
  $$;
REVOKE ALL ON FUNCTION runsten_abandon_webhook_deliveries(timestamptz, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION runsten_abandon_webhook_deliveries(timestamptz, timestamptz) TO runsten_app;

-- Deletes the deliveries ended (delivered or abandoned) before before: they hold copies of
-- the trips and charges.
CREATE FUNCTION runsten_purge_webhook_deliveries(before timestamptz)
  RETURNS integer
  LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = public
  AS $$
    WITH gone AS (
      DELETE FROM webhook_deliveries WHERE coalesce(delivered_at, abandoned_at) < before RETURNING 1)
    SELECT count(*)::integer FROM gone
  $$;
REVOKE ALL ON FUNCTION runsten_purge_webhook_deliveries(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION runsten_purge_webhook_deliveries(timestamptz) TO runsten_app;

CREATE INDEX webhook_deliveries_ended ON webhook_deliveries (coalesce(delivered_at, abandoned_at))
  WHERE next_attempt_at IS NULL;
