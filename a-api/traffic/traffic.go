// Package traffic is how many requests each zone served, per day (ADR-0053, D8): edge nodes count
// them, the control plane adds each node's report to the day it arrived, and management reads the
// total over a window to say whether a zone in log only has seen enough traffic to block.
//
// The table is a SummingMergeTree keyed by (zone, day): every write is an addition, and a read
// sums, so a day split across many writes (or not yet merged) still totals right.
package traffic

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/kit/scope"
)

// DayLayout is how a day is written on the wire.
const DayLayout = "2006-01-02"

// maxRequests bounds one count: more than a node can serve between two reports.
const maxRequests = 1_000_000_000_000

// Count is one zone's requests on one day, as the control plane sends it.
type Count struct {
	ZoneID   string `json:"zoneId"`
	Day      string `json:"day"`
	Requests int64  `json:"requests"`
}

// Row is a checked Count.
type Row struct {
	ZoneID   string
	Day      time.Time
	Requests uint64
}

// Validate checks c: a zone id, a day no later than tomorrow (clocks drift), a positive count.
func (c Count) Validate(now time.Time) (Row, error) {
	var problems []error
	if _, err := uuid.Parse(c.ZoneID); err != nil {
		problems = append(problems, errors.New("zoneId must be a uuid"))
	}
	day, err := time.Parse(DayLayout, c.Day)
	if err != nil {
		problems = append(problems, errors.New("day must be YYYY-MM-DD"))
	} else if day.After(now.UTC().Add(24 * time.Hour)) {
		problems = append(problems, errors.New("day is in the future"))
	}
	if c.Requests <= 0 || c.Requests > maxRequests {
		problems = append(problems, fmt.Errorf("requests must be between 1 and %d", maxRequests))
	}
	if len(problems) > 0 {
		return Row{}, errors.Join(problems...)
	}
	return Row{
		ZoneID:   c.ZoneID,
		Day:      day,
		Requests: uint64(c.Requests),
	}, nil
}

// Statement is a planned read. Empty: the scope matches nothing, so the answer is 0 unread.
type Statement struct {
	SQL   string
	Args  []any
	Empty bool
}

// PlanTotal sums zone's requests from the day of since on, within what s may read.
func PlanTotal(table string, s scope.Scope, zoneID string, since time.Time) (Statement, error) {
	plan, err := s.Plan(map[string]string{"zone": "zone_id"})
	if err != nil {
		return Statement{}, err
	}
	if plan.None || !s.Allows("zone", zoneID) {
		return Statement{Empty: true}, nil
	}
	sql := "SELECT toInt64(sum(requests)) FROM " + table + " WHERE zone_id = ? AND day >= ?"
	args := []any{zoneID, since.UTC().Format(DayLayout)}
	for _, clause := range plan.Clauses {
		cond, more := clause.SQL("?")
		sql += " AND " + cond
		args = append(args, more...)
	}
	return Statement{
		SQL:  sql,
		Args: args,
	}, nil
}
