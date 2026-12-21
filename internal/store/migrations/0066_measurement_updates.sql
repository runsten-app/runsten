-- Existing sessions have no known arrival time.
ALTER TABLE charging_measurements ADD COLUMN received_at timestamptz;
ALTER TABLE charging_measurements ALTER COLUMN received_at SET DEFAULT now();
