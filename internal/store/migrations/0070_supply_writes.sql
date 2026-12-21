-- Older binaries replace all tariff rows and rotate observation IDs without
-- writing supply. Reject those writes after rollback, even for plausible kWh.
CREATE FUNCTION require_supply_writer() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF current_setting('runsten.supply_write', true) IS DISTINCT FROM 'on' THEN
    RAISE EXCEPTION 'a supply-aware writer is required';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END;
$$;

-- A cascading delete of the entire place or account remains possible.
CREATE TRIGGER protect_feed_in BEFORE DELETE ON place_tariffs
  FOR EACH ROW WHEN (OLD.feed_in_per_kwh IS NOT NULL AND pg_trigger_depth() = 0)
  EXECUTE FUNCTION require_supply_writer();

CREATE TRIGGER protect_supply BEFORE UPDATE OF id ON charging_measurements
  FOR EACH ROW WHEN (OLD.supply IS NOT NULL AND OLD.id IS DISTINCT FROM NEW.id)
  EXECUTE FUNCTION require_supply_writer();
