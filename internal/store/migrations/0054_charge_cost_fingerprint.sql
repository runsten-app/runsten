-- Deduplication fingerprint for costs imported from a receipt or statement (CSV,
-- Factur-X). Per account, nullable: costs entered by hand have none, and deleting a cost
-- frees its fingerprint so the receipt can be imported again.
ALTER TABLE charge_costs ADD COLUMN import_fingerprint text CHECK (import_fingerprint <> '');

CREATE UNIQUE INDEX charge_costs_import_fingerprint
  ON charge_costs (account_id, import_fingerprint)
  WHERE import_fingerprint IS NOT NULL;
