// Package store keeps security events in ClickHouse (ADR-0020).
//
// One MergeTree table, partitioned by day and ordered by (zone_id, occurred_at, id):
// most reads are zone-scoped and time-bounded, so that order lets
// ClickHouse skip almost everything it doesn't need. Retention is the table's own TTL — expired
// parts are dropped by the server, replacing the batched DELETE sweep the Postgres version
// needed. The schema is changed only by `analytics-api migrate` (migrate.go), never at boot; a
// changed ANALYTICS_RETENTION_DAYS takes effect with `analytics-api migrate retention`.
package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/scope"

	"github.com/metap-org/waap/a-api/events"
	"github.com/metap-org/waap/a-api/traffic"
)

// ErrNotFound: no event with that id in the caller's tenant.
var ErrNotFound = errors.New("event not found")

// EventRepository is what the HTTP layer needs from the event storage; ClickHouse implements it,
// tests fake it.
type EventRepository interface {
	Insert(ctx context.Context, evs []events.Event) error
	// Reads take the scope of whoever reads (roadmap 121), never a bare tenant: the zero Scope is
	// refused, and a scope limited to nothing answers empty without a query.
	List(ctx context.Context, s scope.Scope, q events.ListQuery) (Page, error)
	Get(ctx context.Context, s scope.Scope, id uuid.UUID) (events.Event, error)
	Aggregate(ctx context.Context, s scope.Scope, q events.AggregateQuery) ([]map[string]any, error)
	Ping(ctx context.Context) error
}

// TrafficRepository keeps how many requests each zone served per day (package traffic).
type TrafficRepository interface {
	AddRequests(ctx context.Context, rows []traffic.Row) error
	// Requests is zone's total from the day of since on, within what s may read.
	Requests(ctx context.Context, s scope.Scope, zoneID string, since time.Time) (int64, error)
}

type Page struct {
	Records    []events.Event `json:"records"`
	NextCursor *string        `json:"nextCursor"`
	HasMore    bool           `json:"hasMore"`
}

type ClickHouse struct {
	conn     driver.Conn
	table    string
	requests string
}

var (
	_ EventRepository   = (*ClickHouse)(nil)
	_ TrafficRepository = (*ClickHouse)(nil)
)

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Open connects to dsn (clickhouse://user:pass@host:9000) and uses database for the table.
func Open(ctx context.Context, dsn, database string) (*ClickHouse, error) {
	if !identRe.MatchString(database) {
		return nil, fmt.Errorf("invalid database name %q", database)
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parsing CLICKHOUSE_URL: %w", err)
	}
	opts.Settings = clickhouse.Settings{"max_execution_time": 30}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, err
	}
	if err := conn.Ping(ctx); err != nil {
		return nil, fmt.Errorf("connecting to ClickHouse: %w", err)
	}
	return &ClickHouse{
		conn:     conn,
		table:    database + ".security_events",
		requests: database + ".zone_requests",
	}, nil
}

func (c *ClickHouse) Close() error { return c.conn.Close() }

func (c *ClickHouse) Ping(ctx context.Context) error { return c.conn.Ping(ctx) }

// readCtx caps every read the query API runs (the cost guard of docs 5.8.9): a runaway query is
// stopped by the server rather than left to tie up a connection.
func readCtx(ctx context.Context) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"max_execution_time": 10,
		"max_memory_usage":   1 << 30,
	}))
}

func (c *ClickHouse) Insert(ctx context.Context, evs []events.Event) error {
	if len(evs) == 0 {
		return nil
	}
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO "+c.table+
		" (id, zone_id, triggered_by, triggered_by_id, triggered_by_name, action, source_ip, request_path, ray_id, enforced, occurred_at, ingested_at)")
	if err != nil {
		return err
	}
	for _, e := range evs {
		if err := batch.Append(
			e.ID,
			e.ZoneID,
			e.TriggeredBy,
			e.TriggeredByID,
			e.TriggeredByName,
			e.Action,
			e.SourceIP,
			e.RequestPath,
			e.RayID,
			e.Enforced,
			e.OccurredAt,
			e.IngestedAt,
		); err != nil {
			_ = batch.Abort()
			return err
		}
	}
	return batch.Send()
}

func scanEvent(rows driver.Rows) (events.Event, error) {
	var e events.Event
	err := rows.Scan(&e.ID, &e.ZoneID, &e.TriggeredBy, &e.TriggeredByID, &e.TriggeredByName,
		&e.Action, &e.SourceIP, &e.RequestPath, &e.RayID, &e.Enforced, &e.OccurredAt, &e.IngestedAt)
	e.OccurredAt, e.IngestedAt = e.OccurredAt.UTC(), e.IngestedAt.UTC()
	return e, err
}

func (c *ClickHouse) List(ctx context.Context, s scope.Scope, q events.ListQuery) (Page, error) {
	plan, err := events.PlanList(c.table, s, q)
	if err != nil {
		return Page{}, err
	}
	if plan.Empty {
		return Page{Records: []events.Event{}}, nil
	}
	rows, err := c.conn.Query(readCtx(ctx), plan.SQL, plan.Args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	page := Page{Records: []events.Event{}}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return Page{}, err
		}
		page.Records = append(page.Records, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if len(page.Records) > plan.Limit {
		page.Records = page.Records[:plan.Limit]
		page.HasMore = true
		cursor := events.EncodeCursor(page.Records[plan.Limit-1])
		page.NextCursor = &cursor
	}
	return page, nil
}

func (c *ClickHouse) Get(ctx context.Context, s scope.Scope, id uuid.UUID) (events.Event, error) {
	stmt, err := events.PlanGet(c.table, s, id)
	if err != nil {
		return events.Event{}, err
	}
	if stmt.Empty {
		return events.Event{}, ErrNotFound
	}
	rows, err := c.conn.Query(readCtx(ctx), stmt.SQL, stmt.Args...)
	if err != nil {
		return events.Event{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return events.Event{}, err
		}
		return events.Event{}, ErrNotFound
	}
	return scanEvent(rows)
}

// Aggregate returns rows shaped like metap's aggregate output: {"bucket"?, "group"?, <metric>...},
// bucket as an RFC 3339 string, every metric a float.
func (c *ClickHouse) Aggregate(
	ctx context.Context,
	s scope.Scope,
	q events.AggregateQuery,
) ([]map[string]any, error) {
	plan, err := events.PlanAggregate(c.table, s, q)
	if err != nil {
		return nil, err
	}
	if plan.Empty {
		return []map[string]any{}, nil
	}
	rows, err := c.conn.Query(readCtx(ctx), plan.SQL, plan.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var bucket time.Time
		var group string
		metrics := make([]float64, len(plan.Metrics))
		var dest []any
		if plan.HasBucket {
			dest = append(dest, &bucket)
		}
		if plan.HasGroup {
			dest = append(dest, &group)
		}
		for i := range metrics {
			dest = append(dest, &metrics[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		if plan.HasBucket {
			row["bucket"] = bucket.UTC().Format(time.RFC3339)
		}
		if plan.HasGroup {
			row["group"] = group
		}
		for i, key := range plan.Metrics {
			row[key] = metrics[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// AddRequests adds counts to their zone's day.
func (c *ClickHouse) AddRequests(ctx context.Context, rows []traffic.Row) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO "+c.requests+" (zone_id, day, requests)")
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := batch.Append(r.ZoneID, r.Day, r.Requests); err != nil {
			return err
		}
	}
	return batch.Send()
}

// Requests sums zone's requests from the day of since on.
func (c *ClickHouse) Requests(
	ctx context.Context,
	s scope.Scope,
	zoneID string,
	since time.Time,
) (int64, error) {
	st, err := traffic.PlanTotal(c.requests, s, zoneID, since)
	if err != nil {
		return 0, &events.InvalidQueryError{Message: err.Error()}
	}
	if st.Empty {
		return 0, nil
	}
	var total int64
	if err := c.conn.QueryRow(readCtx(ctx), st.SQL, st.Args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}
