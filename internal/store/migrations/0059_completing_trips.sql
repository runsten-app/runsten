-- An imported trip that starts at or after the vehicle's first snapshot is kept to
-- complete the derived trip it matches, with its exact times and its track (ADR 0057):
-- never shown as a trip of its own. The match is made as the trips are read, since a
-- rebuild replaces the derived rows. An import job counts them apart.
ALTER TABLE imported_trips ADD COLUMN completing boolean NOT NULL DEFAULT false;

ALTER TABLE import_jobs ADD COLUMN completing integer NOT NULL DEFAULT 0 CHECK (completing >= 0);
