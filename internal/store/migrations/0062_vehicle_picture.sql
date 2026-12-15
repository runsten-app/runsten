-- Only the resized PNG survives. A new version changes the browser's image URL
-- without loading the bytes when listing vehicles.
ALTER TABLE vehicles
  ADD COLUMN custom_picture bytea,
  ADD COLUMN picture_version uuid,
  ADD CHECK ((custom_picture IS NULL) = (picture_version IS NULL));
