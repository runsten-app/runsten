-- An event is dated by its started_before, the first instant it had certainly started
-- (core.Dated): the lists are ordered by it, newest first, and the statistics read the
-- events dated in a period. Its started_after only says it had not started yet: for a
-- vehicle out of reach overnight, the evening before. The indexes on started_after stay,
-- renamed: the lists keep the events that may overlap a period by it.
ALTER INDEX trips_newest_first RENAME TO trips_started_after;
ALTER INDEX charges_newest_first RENAME TO charges_started_after;

CREATE INDEX trips_newest_first ON trips (vehicle_id, started_before DESC, detected_at DESC);
CREATE INDEX charges_newest_first ON charges (vehicle_id, started_before DESC, detected_at DESC);
