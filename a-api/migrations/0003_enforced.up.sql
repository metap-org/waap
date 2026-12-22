-- Whether the edge applied the event's action to the request (ADR-0053): false when monitor mode or
-- a log-only rule held it back. Null for events from before this column, and for an edge that does
-- not send it.
ALTER TABLE {{database}}.security_events ADD COLUMN IF NOT EXISTS enforced Nullable(Bool) AFTER ray_id
