-- The place of a charge set by hand: a place of the account, or place_id NULL, outside
-- every place. Its position no longer decides it: the car may have told it late, or
-- not at all. The user's writing, as an entered cost or a trip's mark is: a rebuild
-- never touches it.
--
-- A derived charge is named by its detection time, as an entered cost names it, without
-- a foreign key: a derivation deletes and inserts the charges again. Its window when the
-- place was set finds it again should a change of the detection move its detected_at.
-- An imported charge is named by its source and its ID there. A place deleted takes its
-- marks with it: the charges take their place from their position again.
CREATE TABLE charge_places (
  id                 uuid        NOT NULL DEFAULT gen_random_uuid(),
  account_id         uuid        NOT NULL,
  vehicle_id         uuid        NOT NULL,
  charge_detected_at timestamptz,
  window_after       timestamptz,
  window_before      timestamptz,
  source             text,
  source_id          text,
  place_id           uuid,
  set_at             timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE,
  FOREIGN KEY (account_id, place_id) REFERENCES places (account_id, id) ON DELETE CASCADE,
  -- A derived charge's place, or an imported one's.
  CHECK ((charge_detected_at IS NOT NULL AND window_after IS NOT NULL AND window_before IS NOT NULL
          AND window_after <= window_before AND source IS NULL AND source_id IS NULL)
      OR (charge_detected_at IS NULL AND window_after IS NULL AND window_before IS NULL
          AND source IS NOT NULL AND source_id IS NOT NULL))
);
CREATE UNIQUE INDEX charge_places_derived ON charge_places (vehicle_id, charge_detected_at) WHERE charge_detected_at IS NOT NULL;
CREATE UNIQUE INDEX charge_places_imported ON charge_places (vehicle_id, source, source_id) WHERE source IS NOT NULL;
CREATE INDEX charge_places_place ON charge_places (account_id, place_id);

ALTER TABLE charge_places ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON charge_places TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON charge_places TO runsten_app;
