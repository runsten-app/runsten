-- Optional comparison only. Derivation and charge filtering use the automatic capacity.
ALTER TABLE vehicles ADD COLUMN capacity_when_new_kwh double precision
  CHECK (capacity_when_new_kwh > 0 AND capacity_when_new_kwh < 'Infinity'::double precision);
