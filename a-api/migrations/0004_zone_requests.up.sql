-- How many requests each zone served per day (ADR-0053, D8): edge nodes count, the control plane
-- adds each report to its day. A SummingMergeTree adds rows of the same (zone_id, day) when it
-- merges; reads sum anyway, so an unmerged day still totals right. Kept as long as the events.
CREATE TABLE IF NOT EXISTS {{database}}.zone_requests (
	zone_id  String,
	day      Date,
	requests UInt64
) ENGINE = SummingMergeTree(requests)
ORDER BY (zone_id, day)
TTL day + INTERVAL {{retention_days}} DAY
