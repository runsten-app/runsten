-- The data a reverse geocoder found each address in, and the attribution its licence
-- requires near the address (core.AddressSource): OpenStreetMap's for most, another's
-- for some (Geoapify answers from OpenAddresses, Who's On First…), which varies from one
-- answer to the next, hence kept with each. NULL while unresolved, for a cell the
-- geocoder knew no address of, and for the addresses resolved before this migration:
-- those are credited to OpenStreetMap, the source of Nominatim's and OpenCage's (Geoapify,
-- whose sources vary, shipped in no release before it).
ALTER TABLE geocoded_positions
  ADD COLUMN source_name        text,
  ADD COLUMN source_attribution text,
  ADD COLUMN source_url         text;
