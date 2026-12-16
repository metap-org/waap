-- The ray id the edge showed a blocked or challenged visitor (UC-61): what a report of a mistaken
-- block names, so the SOC can find the event. Empty for events from before this column, and for
-- an edge that does not send one.
ALTER TABLE {{database}}.security_events ADD COLUMN IF NOT EXISTS ray_id String DEFAULT '' AFTER request_path
