-- The fuel a plug-in hybrid's trip burned, in litres, and what the rounding of the vehicle's
-- figures may make of it, either way: both or neither.
ALTER TABLE trips
    ADD COLUMN fuel_l double precision CHECK (fuel_l >= 0),
    ADD COLUMN fuel_error_l double precision CHECK (fuel_error_l >= 0),
    ADD CONSTRAINT trips_fuel_error CHECK ((fuel_l IS NULL) = (fuel_error_l IS NULL));

-- As 0077: the readings it is derived from were stored since the first poll. Without its
-- cursor, the next pass of the collector derives the vehicle's history again.
DELETE FROM derivation_cursors c
WHERE EXISTS (
  SELECT FROM snapshots s
  WHERE s.vehicle_id = c.vehicle_id AND s.source = 'volvo' AND s.endpoint = 'fuel'
    AND jsonb_path_exists(s.payload, '$.data.fuelAmount.value ? (@ > 0)')
);
