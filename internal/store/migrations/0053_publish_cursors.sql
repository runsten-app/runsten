-- How far each vehicle's settled trips and charges were handed on to the webhooks (ADR 0056
-- §5): those detected after published_until, up to the derivation's settled_at, are queued
-- next, once, in the transaction that moves it. Created at the derivation's settled_at of
-- the first pass that finds none: nothing of the past is sent. Rebuilding the derivation
-- leaves it alone, so that the events recomputed before it are not sent again.
CREATE TABLE publish_cursors (
  account_id      uuid        NOT NULL,
  vehicle_id      uuid        NOT NULL,
  published_until timestamptz NOT NULL,
  PRIMARY KEY (vehicle_id),
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE
);

ALTER TABLE publish_cursors ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON publish_cursors TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON publish_cursors TO runsten_app;
