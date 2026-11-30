-- The account's webhooks: addresses the collector sends its settled trips and charges to,
-- signed as Standard Webhooks sign them (ADR 0056). Several per account, each with its
-- secret and the events it wants.
--
-- The secret is encrypted by the application, bound to the account and to its column, as
-- the MQTT broker's password; previous_secret is the one a rotation replaced, sealed again
-- for its own column, which still signs until previous_secret_until.
CREATE TABLE webhook_endpoints (
  id                    uuid        NOT NULL DEFAULT gen_random_uuid(),
  account_id            uuid        NOT NULL REFERENCES accounts ON DELETE CASCADE,
  url                   text        NOT NULL CHECK (url ~ '^https?://' AND char_length(url) <= 2048),
  description           text        NOT NULL CHECK (char_length(description) <= 200),
  events                text[]      NOT NULL CHECK (cardinality(events) > 0
                                      AND events <@ ARRAY['trip.completed', 'charge.completed']),
  secret                bytea       NOT NULL,
  previous_secret       bytea,
  previous_secret_until timestamptz,
  -- Nothing is queued for a disabled address. user: by the user; failing: every delivery
  -- failed for days; gone: it answered 410 Gone.
  disabled_at           timestamptz,
  disabled_reason       text        CHECK (disabled_reason IN ('user', 'failing', 'gone')),
  created_at            timestamptz NOT NULL,
  updated_at            timestamptz NOT NULL,
  PRIMARY KEY (id),
  UNIQUE (account_id, id),
  CHECK ((previous_secret IS NULL) = (previous_secret_until IS NULL)),
  CHECK ((disabled_at IS NULL) = (disabled_reason IS NULL))
);
CREATE INDEX webhook_endpoints_by_account ON webhook_endpoints (account_id, created_at);

ALTER TABLE webhook_endpoints ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON webhook_endpoints TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON webhook_endpoints TO runsten_app;

-- A delivery of an event to an address: its id is the webhook-id, the same at every
-- attempt; its payload is built and frozen when queued. Pending while next_attempt_at is
-- set; then delivered, or abandoned after its last attempt. Gone with its address, and
-- with its vehicle (a copy of its trips and charges); vehicle_id is null for a test.
CREATE TABLE webhook_deliveries (
  id              uuid        NOT NULL DEFAULT gen_random_uuid(),
  account_id      uuid        NOT NULL REFERENCES accounts ON DELETE CASCADE,
  endpoint_id     uuid        NOT NULL,
  vehicle_id      uuid,
  event_type      text        NOT NULL CHECK (event_type IN ('trip.completed', 'charge.completed', 'webhook.test')),
  payload         jsonb       NOT NULL,
  created_at      timestamptz NOT NULL,
  attempts        integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  next_attempt_at timestamptz,
  last_attempt_at timestamptz,
  -- The HTTP status of the latest attempt, when it got one.
  last_status     integer     CHECK (last_status BETWEEN 100 AND 599),
  -- The kind of its failure, never the response's body.
  last_failure    text        CHECK (last_failure IN ('unreachable', 'refused_address', 'tls', 'timeout', 'redirect',
                                'http_status')),
  delivered_at    timestamptz,
  abandoned_at    timestamptz,
  PRIMARY KEY (id),
  FOREIGN KEY (account_id, endpoint_id) REFERENCES webhook_endpoints (account_id, id) ON DELETE CASCADE,
  FOREIGN KEY (account_id, vehicle_id) REFERENCES vehicles (account_id, id) ON DELETE CASCADE,
  CHECK (delivered_at IS NULL OR abandoned_at IS NULL),
  CHECK ((next_attempt_at IS NULL) = (delivered_at IS NOT NULL OR abandoned_at IS NOT NULL)),
  CHECK ((event_type = 'webhook.test') = (vehicle_id IS NULL))
);
CREATE INDEX webhook_deliveries_by_endpoint ON webhook_deliveries (endpoint_id, created_at);
CREATE INDEX webhook_deliveries_by_vehicle ON webhook_deliveries (account_id, vehicle_id) WHERE vehicle_id IS NOT NULL;
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (next_attempt_at) WHERE next_attempt_at IS NOT NULL;

ALTER TABLE webhook_deliveries ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON webhook_deliveries TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());
GRANT SELECT, INSERT, UPDATE, DELETE ON webhook_deliveries TO runsten_app;
