ALTER TABLE charging_measurements ADD COLUMN supply jsonb;
ALTER TABLE place_tariffs ADD COLUMN feed_in_per_kwh numeric(10,5)
  CHECK (feed_in_per_kwh BETWEEN 0 AND 10000);
