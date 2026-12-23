ALTER TABLE charging_measurements ADD COLUMN periods jsonb;

-- An older API replacing a session after rollback would silently retain
-- the previous breakdown under a new total. Reject such replacements.
CREATE FUNCTION require_period_writer() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF current_setting('runsten.period_write', true) IS DISTINCT FROM 'on' THEN
    RAISE EXCEPTION 'a delivery-period-aware writer is required';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER protect_periods BEFORE UPDATE OF id ON charging_measurements
  FOR EACH ROW WHEN (OLD.periods IS NOT NULL AND OLD.id IS DISTINCT FROM NEW.id)
  EXECUTE FUNCTION require_period_writer();

-- Fail the lookup rather than hiding a breakdown and silently falling back
-- to the vehicle's estimate. Never signal another account's rows.
CREATE FUNCTION check_period_reader() RETURNS boolean LANGUAGE plpgsql STABLE AS $$
BEGIN
  IF current_setting('runsten.period_read', true) IS DISTINCT FROM 'on' THEN
    RAISE EXCEPTION 'a delivery-period-aware reader is required';
  END IF;
  RETURN true;
END;
$$;

CREATE POLICY period_reader ON charging_measurements AS RESTRICTIVE
  FOR SELECT TO runsten_app USING (
    CASE WHEN account_id = runsten_current_account() AND periods IS NOT NULL
      THEN check_period_reader() ELSE true END
  );

-- ON CONFLICT skips UPDATE triggers when its WHERE clause is false.
-- Older writers take the same per-key advisory lock before the INSERT.
CREATE FUNCTION check_period_replacement() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF current_setting('runsten.period_write', true) IS DISTINCT FROM 'on'
     AND EXISTS (SELECT FROM charging_measurements
       WHERE account_id=NEW.account_id AND source=NEW.source
         AND instance=NEW.instance AND external_key=NEW.external_key
         AND periods IS NOT NULL) THEN
    RAISE EXCEPTION 'a delivery-period-aware writer is required';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER protect_period_replacement BEFORE INSERT ON charging_measurements
  FOR EACH ROW WHEN (NEW.method <> 'manual')
  EXECUTE FUNCTION check_period_replacement();
