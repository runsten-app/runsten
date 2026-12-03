-- A place's meter readings, entered by the user: the index of a meter, most often a
-- MID-certified one (the home charger's, or a dedicated one), at the time it was read. The
-- statement of the charges at the place takes the readings closest to its period's bounds
-- and states their difference as the period's energy, from the meter. Nothing here is
-- derived: a rebuild never touches it.
CREATE TABLE meter_readings (
  id         uuid          NOT NULL DEFAULT gen_random_uuid(),
  account_id uuid          NOT NULL,
  place_id   uuid          NOT NULL,
  read_at    timestamptz   NOT NULL,
  index_kwh  numeric(12,3) NOT NULL CHECK (index_kwh >= 0),
  created_at timestamptz   NOT NULL DEFAULT now(),
  PRIMARY KEY (id),
  -- One reading of a place's meter at a time.
  UNIQUE (place_id, read_at),
  FOREIGN KEY (account_id, place_id) REFERENCES places (account_id, id) ON DELETE CASCADE
);

ALTER TABLE meter_readings ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON meter_readings TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, DELETE ON meter_readings TO runsten_app;
