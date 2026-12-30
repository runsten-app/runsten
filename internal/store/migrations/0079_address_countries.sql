-- The country of each address (ISO 3166-1 alpha-2), as the reverse geocoder tells it: it
-- says which country's average pump price a refuel takes. Empty when the geocoder does not
-- tell it; NULL while unresolved, and for the addresses resolved before this migration,
-- which are asked for once more when a refuel needs their country (Store.AddressCountries).
ALTER TABLE geocoded_positions
  ADD COLUMN country text CHECK (country = '' OR country ~ '^[A-Z]{2}$'),
  -- Unresolved again, an address asked for once more keeps its text until the answer.
  DROP CONSTRAINT geocoded_positions_check,
  ADD CONSTRAINT geocoded_positions_check CHECK (resolved_at IS NULL OR address IS NOT NULL);
