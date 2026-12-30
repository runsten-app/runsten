-- The refuels of a plug-in hybrid, derived from the snapshots as the trips and charges,
-- deleted and recomputed with them: detected_at, the first reading of the risen level,
-- identifies a refuel for its vehicle.

CREATE TABLE refuels (
  account_id     uuid             NOT NULL,
  vehicle_id     uuid             NOT NULL,
  detected_at    timestamptz      NOT NULL,
  filled_after   timestamptz      NOT NULL,
  filled_before  timestamptz      NOT NULL,
  -- The tank's levels on both sides of the rise, in litres, and what was burned between
  -- them, NULL when the trip meter does not tell it.
  level_before_l double precision NOT NULL,
  level_after_l  double precision NOT NULL,
  burned_l       double precision CHECK (burned_l >= 0),
  odometer_km    double precision,
  lat            double precision,
  lon            double precision,
  sources        text[]           NOT NULL CHECK (cardinality(sources) > 0),
  PRIMARY KEY (vehicle_id, detected_at),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE,
  CHECK (filled_after <= filled_before AND filled_after <= detected_at),
  CHECK (level_before_l < level_after_l),
  CHECK ((lat IS NULL) = (lon IS NULL))
);

-- What the user paid for a refuel, named by its detection time without a foreign key, as
-- charge_costs names a charge: a derivation deletes and inserts the refuels again. The
-- window finds the refuel again should its detected_at move.
CREATE TABLE refuel_costs (
  id                 uuid             NOT NULL DEFAULT gen_random_uuid(),
  account_id         uuid             NOT NULL,
  vehicle_id         uuid             NOT NULL,
  refuel_detected_at timestamptz      NOT NULL,
  window_after       timestamptz      NOT NULL,
  window_before      timestamptz      NOT NULL,
  amount_minor       bigint           NOT NULL CHECK (amount_minor >= 0), -- 0 is free
  litres             double precision CHECK (litres > 0), -- from the receipt
  note               text             NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
  entered_at         timestamptz      NOT NULL DEFAULT now(),
  PRIMARY KEY (id),
  UNIQUE (account_id, id),
  UNIQUE (vehicle_id, refuel_detected_at),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE,
  CHECK (window_after <= window_before)
);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['refuels', 'refuel_costs'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY account_isolation ON %I TO runsten_app
                    USING (account_id = runsten_current_account())
                    WITH CHECK (account_id = runsten_current_account())', t);
  END LOOP;
END $$;

GRANT SELECT, INSERT, UPDATE, DELETE ON refuels, refuel_costs TO runsten_app;

-- The tank's level was stored since the first poll. Without its cursor, the next pass of
-- the collector derives the history of a vehicle again, with its refuels: only one whose
-- tank ever held something, an electric Volvo telling an empty one.
DELETE FROM derivation_cursors c
WHERE EXISTS (
  SELECT FROM snapshots s
  WHERE s.vehicle_id = c.vehicle_id AND s.source = 'volvo' AND s.endpoint = 'fuel'
    AND jsonb_path_exists(s.payload, '$.data.fuelAmount.value ? (@ > 0)')
);
