-- Observations belong to the installation, independently of any derived charge.
CREATE TABLE charging_measurements (
  account_id uuid NOT NULL,
  source text NOT NULL,
  instance text NOT NULL,
  external_key text NOT NULL,
  charger text NOT NULL,
  place_id uuid NOT NULL,
  vehicle_id uuid,
  started_at timestamptz NOT NULL,
  ended_at timestamptz NOT NULL CHECK (ended_at > started_at),
  kwh double precision NOT NULL CHECK (kwh >= 0 AND kwh < 'Infinity'),
  resolution_kwh double precision NOT NULL CHECK (resolution_kwh > 0 AND resolution_kwh < 'Infinity'),
  coverage text NOT NULL CHECK (coverage IN ('complete', 'partial', 'unknown')),
  method text NOT NULL CHECK (method IN ('session', 'counter_delta')),
  PRIMARY KEY (account_id, source, instance, external_key),
  FOREIGN KEY (account_id, place_id) REFERENCES places (account_id, id) ON DELETE CASCADE,
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE
);
CREATE INDEX charging_measurements_window ON charging_measurements (account_id, started_at, ended_at);
ALTER TABLE charging_measurements ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON charging_measurements TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON charging_measurements TO runsten_app;

ALTER TABLE api_tokens
  DROP CONSTRAINT api_tokens_scopes_check,
  ADD CONSTRAINT api_tokens_scopes_check CHECK (scopes <@ ARRAY['trips:mark', 'notifications', 'charges:place', 'measurements:write']);
