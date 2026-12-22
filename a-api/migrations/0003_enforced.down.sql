-- DELETES DATA: whether each event's action was applied.
ALTER TABLE {{database}}.security_events DROP COLUMN IF EXISTS enforced
