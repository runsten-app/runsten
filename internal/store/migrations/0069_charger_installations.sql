CREATE TABLE charger_installations (
  account_id uuid NOT NULL,
  id uuid NOT NULL DEFAULT gen_random_uuid(),
  place_id uuid NOT NULL,
  name text NOT NULL,
  source text NOT NULL,
  writer text,
  pairing_hash bytea,
  expires_at timestamptz,
  PRIMARY KEY (account_id, id),
  UNIQUE (account_id, writer),
  FOREIGN KEY (account_id, place_id) REFERENCES places (account_id, id) ON DELETE CASCADE
);
ALTER TABLE charger_installations ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON charger_installations TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON charger_installations TO runsten_app;
