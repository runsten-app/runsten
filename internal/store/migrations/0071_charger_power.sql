-- One provisional sample per vehicle, independent of completed sessions.
CREATE TABLE charger_power (
  account_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  installation_id uuid NOT NULL,
  FOREIGN KEY (account_id, installation_id) REFERENCES charger_installations (account_id, id) ON DELETE CASCADE,
  detected_at timestamptz NOT NULL,
  sampled_at timestamptz NOT NULL,
  power_w double precision NOT NULL CHECK (power_w BETWEEN 0 AND 1000000),
  PRIMARY KEY (account_id, vehicle_id),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE
);
ALTER TABLE charger_power ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON charger_power TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON charger_power TO runsten_app;
