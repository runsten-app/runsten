-- Individually selected archives may omit another drive in a gap in readings.
-- Existing AAOS Logging imports were all checked against a full manifest.
ALTER TABLE imported_trips ADD COLUMN selected_archive boolean NOT NULL DEFAULT false;
