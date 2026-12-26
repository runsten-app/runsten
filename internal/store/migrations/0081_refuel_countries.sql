-- The country the user corrected for a refuel, which its estimated cost takes before the
-- one of its address: named as refuel_costs names its refuel, and found again as it does.
CREATE TABLE refuel_countries (
  id                 uuid        NOT NULL DEFAULT gen_random_uuid(),
  account_id         uuid        NOT NULL,
  vehicle_id         uuid        NOT NULL,
  refuel_detected_at timestamptz NOT NULL,
  window_after       timestamptz NOT NULL,
  window_before      timestamptz NOT NULL,
  country            text        NOT NULL CHECK (country ~ '^[A-Z]{2}$'), -- ISO 3166-1 alpha-2
  set_at             timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id),
  UNIQUE (vehicle_id, refuel_detected_at),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE,
  CHECK (window_after <= window_before)
);

ALTER TABLE refuel_countries ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON refuel_countries TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());

GRANT SELECT, INSERT, UPDATE, DELETE ON refuel_countries TO runsten_app;
