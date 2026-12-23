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
