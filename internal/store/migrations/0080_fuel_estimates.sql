-- What an account chose of the estimated costs of its refuels: a row turns them on.
CREATE TABLE fuel_estimates (
  account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
  -- The country (ISO 3166-1 alpha-2) of the refuels whose own is not known; NULL for none.
  country    text CHECK (country ~ '^[A-Z]{2}$'),
  PRIMARY KEY (account_id)
);

ALTER TABLE fuel_estimates ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON fuel_estimates TO runsten_app
  USING (account_id = runsten_current_account())
  WITH CHECK (account_id = runsten_current_account());

GRANT SELECT, INSERT, UPDATE, DELETE ON fuel_estimates TO runsten_app;

-- Whether any account wants the average fuel prices, which are read for the instance:
-- nothing else leaves the function.
CREATE FUNCTION runsten_fuel_prices_wanted() RETURNS boolean
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public
  AS $$ SELECT EXISTS (SELECT FROM fuel_estimates) $$;

REVOKE ALL ON FUNCTION runsten_fuel_prices_wanted() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION runsten_fuel_prices_wanted() TO runsten_app;
