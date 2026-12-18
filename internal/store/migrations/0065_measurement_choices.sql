-- Keep driver decisions on the observation, outside the rebuilt event tables.
-- A manual total uses the charge's outer bounds and needs no saved place.
ALTER TABLE charging_measurements
  ALTER COLUMN place_id DROP NOT NULL,
  DROP CONSTRAINT charging_measurements_method_check,
  ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid(),
  ADD COLUMN manual_place uuid,
  ADD COLUMN chosen_vehicle uuid,
  ADD COLUMN chosen_start timestamptz,
  ADD COLUMN chosen_end timestamptz,
  ADD COLUMN chosen_place uuid,
  ADD UNIQUE (account_id, id),
  ADD CHECK ((method IN ('session','counter_delta') AND place_id IS NOT NULL)
          OR (method = 'manual' AND place_id IS NULL AND vehicle_id IS NOT NULL AND coverage = 'complete')),
  ADD FOREIGN KEY (account_id, chosen_vehicle) REFERENCES vehicles (account_id, id) ON DELETE SET NULL (chosen_vehicle);

CREATE UNIQUE INDEX one_manual_total ON charging_measurements
  (account_id, vehicle_id, started_at, ended_at) WHERE method = 'manual';
CREATE UNIQUE INDEX one_chosen_total ON charging_measurements
  (account_id, chosen_vehicle, chosen_start, chosen_end) WHERE chosen_vehicle IS NOT NULL;
