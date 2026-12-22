-- Keep these invariants even while an older API handles writes during rollback.
CREATE FUNCTION invalidate_charger_power() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM charger_power WHERE account_id=OLD.account_id AND installation_id=OLD.id;
  RETURN NEW;
END;
$$;

CREATE TRIGGER invalidate_charger_power AFTER UPDATE OF writer ON charger_installations
  FOR EACH ROW WHEN (OLD.writer IS DISTINCT FROM NEW.writer)
  EXECUTE FUNCTION invalidate_charger_power();

CREATE FUNCTION remember_charger_session() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE charger_installations SET received=true
    WHERE account_id=NEW.account_id AND source=NEW.source AND id::text=NEW.instance
      AND place_id=NEW.place_id AND NOT received;
  RETURN NEW;
END;
$$;

CREATE TRIGGER remember_charger_session AFTER INSERT OR UPDATE OF place_id ON charging_measurements
  FOR EACH ROW EXECUTE FUNCTION remember_charger_session();

UPDATE charger_installations i SET received=true WHERE NOT received AND EXISTS (
  SELECT 1 FROM charging_measurements m WHERE m.account_id=i.account_id
    AND m.source=i.source AND m.instance=i.id::text AND m.place_id=i.place_id
);
