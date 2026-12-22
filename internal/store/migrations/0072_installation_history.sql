-- Retain only the fact of first receipt, independently of session retention.
ALTER TABLE charger_installations ADD COLUMN received boolean NOT NULL DEFAULT false;
UPDATE charger_installations i SET received=true WHERE EXISTS (
  SELECT 1 FROM charging_measurements m WHERE m.account_id=i.account_id
    AND m.source=i.source AND m.instance=i.id::text AND m.place_id=i.place_id
);
