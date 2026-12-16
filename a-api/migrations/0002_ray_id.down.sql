-- DELETES DATA: every event's ray id.
ALTER TABLE {{database}}.security_events DROP COLUMN IF EXISTS ray_id
