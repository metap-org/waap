// Layer: APP · service. Staged enforcement (docs/delivery/management/09-bat-chan-theo-bac.md, ADR-0053):
// what the held-back rules of a zone would have done, and turning blocking on in one step.

// Package enforcement is the two actions of staged enforcement on waf.zones: enforcementReadiness
// reads, as the caller, what each held-back firewall rule would have blocked or challenged in the
// last 7 days; enableEnforcement enforces the zone with the rules the caller chose and puts the
// others in log only, as one change (a change request under change control, at once without).
package enforcement

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

const (
	// WindowDays is how far back the report reads events, and how long a rule should have been held
	// back before it blocks (OG3, OQ-17). Never a gate: the report warns, enabling is still allowed.
	WindowDays = 7
	// maxGroups bounds one grouping read; more distinct addresses than this read as "at least".
	maxGroups = 500
	// maxReports bounds the open false positive reports looked at.
	maxReports = 100
	// MinRequests is the real traffic a zone should have served in the window before it blocks
	// (OG3, OQ-17). Like WindowDays, a warning only.
	MinRequests = 10_000
	// A rule is suspect when more than half of what it would have acted on hit one path, once it
	// would have acted at least this often (fewer is too little to say).
	minOnePathEvents = 10
)

// Reasons a held-back rule is suspect of blocking real visitors.
const (
	ReasonOpenReports = "openReports"
	ReasonOnePath     = "onePath"
)

// Changes is how enabling writes: the change request service, the one way a set of policy
// operations is checked and applied.
type Changes interface {
	ApplyNow(
		ctx context.Context,
		who *permission.RequestContext,
		zoneID uuid.UUID,
		in changes.ProposeInput,
	) (changes.Outcome, error)
	Propose(
		ctx context.Context,
		who *permission.RequestContext,
		zoneID uuid.UUID,
		in changes.ProposeInput,
	) (changes.Outcome, error)
}

// Traffic says how many requests a zone served (counted by the edge, D8).
type Traffic interface {
	RequestsSince(ctx context.Context, zoneID uuid.UUID, since time.Time) (int64, error)
}

// Service serves the two actions.
type Service struct {
	// Records is the record backend REST serves: it holds waf.security_events too, with request
	// data hidden from a caller who may not see it.
	Records action.Backend
	Changes Changes
	// Traffic is optional: without it, or when it fails, the report has no request count and the
	// warning goes by days only.
	Traffic Traffic
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Readiness is what enforcementReadiness answers.
type Readiness struct {
	ProtectionMode string  `json:"protectionMode"`
	MonitorSince   *string `json:"monitorSince,omitempty"`
	WindowDays     int     `json:"windowDays"`
	// EnoughData: every held-back rule has been held back for WindowDays, and the zone served
	// MinRequests in the window when that count is known. A warning only.
	EnoughData bool `json:"enoughData"`
	// Requests the zone served in the window (D8); nil when unknown.
	Requests    *int64          `json:"requests,omitempty"`
	MinRequests int             `json:"minRequests"`
	Rules       []RuleReadiness `json:"rules"`
	// RequestDataHidden: the caller may not see request data, so addresses and paths are left out.
	RequestDataHidden bool `json:"requestDataHidden,omitempty"`
	// ReportsHidden: the caller may not read false positive reports, so none are counted.
	ReportsHidden bool `json:"reportsHidden,omitempty"`
}

// RuleReadiness is one firewall rule of the zone. The numbers are for held-back rules only.
type RuleReadiness struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Action       string  `json:"action"`
	Mode         string  `json:"mode"`
	Enabled      bool    `json:"enabled"`
	LogOnlySince *string `json:"logOnlySince,omitempty"`
	// HeldBack: the edge only logs it now (the zone monitors, or the rule is log only).
	HeldBack bool `json:"heldBack"`
	// HeldBackDays since it was held back; nil when that date is unknown.
	HeldBackDays *int `json:"heldBackDays,omitempty"`
	EnoughData   bool `json:"enoughData"`
	// WouldAct is how many requests it would have blocked or challenged in the window.
	WouldAct        int      `json:"wouldAct"`
	Addresses       *int     `json:"addresses,omitempty"`
	AddressesCapped bool     `json:"addressesCapped,omitempty"`
	TopPath         *string  `json:"topPath,omitempty"`
	TopPathShare    *float64 `json:"topPathShare,omitempty"`
	OpenReports     int      `json:"openReports"`
	Suspect         bool     `json:"suspect"`
	Reasons         []string `json:"reasons"`
}

// EnableInput lists the rules that block; every other rule of the zone goes to log only.
type EnableInput struct {
	Enforce []string `json:"enforce"`
}

// EnableResult is what enableEnforcement answers, as a rollback does.
type EnableResult struct {
	// Applied: done (change control off). Otherwise ChangeRequestID names the draft that does it.
	Applied         bool                `json:"applied"`
	ChangeRequestID string              `json:"changeRequestId,omitempty"`
	Operations      int                 `json:"operations"`
	Diff            []changes.DiffEntry `json:"diff"`
	Check           changes.CheckResult `json:"check"`
}

// rule is a firewall rule as the report and enabling read it.
type rule struct {
	record action.Record
	id     string
	mode   string // empty reads as enforce
}

// Readiness is the action enforcementReadiness.
func (s Service) Readiness(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (Readiness, error) {
	now := s.now()
	zone, rules, err := s.zoneAndRules(ctx, who, id)
	if err != nil {
		return Readiness{}, err
	}
	mode, _ := jx.AsString(zone.Data[model.FieldProtectionMode])
	monitor := mode != model.ProtectionEnforce
	monitorSince := stringOf(zone.Data[model.FieldMonitorSince])
	since := now.Add(-WindowDays * 24 * time.Hour)
	counts, err := s.wouldAct(ctx, who, id, since)
	if err != nil {
		return Readiness{}, err
	}
	reports, reportsHidden, err := s.openReports(ctx, who, id)
	if err != nil {
		return Readiness{}, err
	}
	out := Readiness{
		ProtectionMode: mode,
		MonitorSince:   monitorSince,
		WindowDays:     WindowDays,
		EnoughData:     true,
		MinRequests:    MinRequests,
		Rules:          []RuleReadiness{},
		ReportsHidden:  reportsHidden,
	}
	for _, r := range rules {
		rr := RuleReadiness{
			ID:           r.id,
			Mode:         r.mode,
			LogOnlySince: stringOf(r.record.Data[model.FieldLogOnlySince]),
			Reasons:      []string{},
		}
		rr.Name, _ = jx.AsString(r.record.Data[model.FieldName])
		rr.Action, _ = jx.AsString(r.record.Data[model.FieldAction])
		rr.Enabled, _ = jx.AsBool(r.record.Data[model.FieldEnabled])
		rr.HeldBack = monitor || r.mode == model.RuleModeLogOnly
		if !rr.HeldBack {
			out.Rules = append(out.Rules, rr)
			continue
		}
		var starts []*string
		if monitor {
			starts = append(starts, monitorSince)
		}
		if r.mode == model.RuleModeLogOnly {
			starts = append(starts, rr.LogOnlySince)
		}
		rr.HeldBackDays = heldBackDays(starts, r.record.CreatedAt, now)
		rr.EnoughData = rr.HeldBackDays != nil && *rr.HeldBackDays >= WindowDays
		out.EnoughData = out.EnoughData && rr.EnoughData
		rr.WouldAct = counts[r.id]
		rr.OpenReports = reports[r.id]
		if rr.WouldAct > 0 && !out.RequestDataHidden {
			hidden, err := s.detail(ctx, who, id, since, &rr)
			if err != nil {
				return Readiness{}, err
			}
			out.RequestDataHidden = hidden
		}
		if rr.OpenReports > 0 {
			rr.Reasons = append(rr.Reasons, ReasonOpenReports)
		}
		if rr.TopPathShare != nil && rr.WouldAct >= minOnePathEvents && *rr.TopPathShare > 0.5 {
			rr.Reasons = append(rr.Reasons, ReasonOnePath)
		}
		rr.Suspect = len(rr.Reasons) > 0
		out.Rules = append(out.Rules, rr)
	}
	if out.Requests = s.requests(ctx, id, since); out.Requests != nil {
		out.EnoughData = out.EnoughData && *out.Requests >= MinRequests
	}
	return out, nil
}

// requests is what the zone served since since, or nil when that cannot be said: the count is a
// warning's input, so its absence (no Traffic, Analytics down, not migrated yet) never fails the
// report.
func (s Service) requests(ctx context.Context, zoneID uuid.UUID, since time.Time) *int64 {
	if s.Traffic == nil {
		return nil
	}
	n, err := s.Traffic.RequestsSince(ctx, zoneID, since)
	if err != nil {
		slog.Warn("request count unavailable", "zone_id", zoneID, standard.LogError, err)
		return nil
	}
	return &n
}

// Enable is the action enableEnforcement: one change that enforces the zone, enforces the rules in
// in.Enforce and puts every other rule of the zone in log only. Nothing to change is not an error.
func (s Service) Enable(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in EnableInput,
) (EnableResult, error) {
	zone, rules, err := s.zoneAndRules(ctx, who, id)
	if err != nil {
		return EnableResult{}, err
	}
	chosen := map[string]bool{}
	ours := map[string]bool{}
	for _, r := range rules {
		ours[r.id] = true
	}
	for _, ruleID := range in.Enforce {
		if !ours[ruleID] {
			return EnableResult{}, action.Invalid("enforce", "names a rule that is not this zone's")
		}
		chosen[ruleID] = true
	}
	var ops []changes.Operation
	if mode, _ := jx.AsString(
		zone.Data[model.FieldProtectionMode],
	); mode != model.ProtectionEnforce {
		ops = append(ops, changes.Operation{
			Op:     changes.OpUpdate,
			Entity: model.Zones,
			ID:     id.String(),
			Data:   action.Object{model.FieldProtectionMode: jx.String(model.ProtectionEnforce)},
		})
	}
	for _, r := range rules {
		want := model.RuleModeLogOnly
		if chosen[r.id] {
			want = model.RuleModeEnforce
		}
		if r.mode == want {
			continue
		}
		ops = append(ops, changes.Operation{
			Op:     changes.OpUpdate,
			Entity: model.FirewallRules,
			ID:     r.id,
			Data:   action.Object{model.FieldRuleMode: jx.String(want)},
		})
	}
	out := EnableResult{
		Operations: len(ops),
		Diff:       []changes.DiffEntry{},
	}
	if len(ops) == 0 {
		out.Applied = true
		return out, nil
	}
	change := changes.ProposeInput{
		Title:       fmt.Sprintf("Enable blocking: %d of %d rules", len(chosen), len(rules)),
		Description: "Staged enforcement: the zone enforces, the rules not chosen stay log only.",
		Operations:  ops,
	}
	control, err := guard.ChangeControl(ctx, s.Records, id, who)
	if err != nil {
		return EnableResult{}, err
	}
	var outcome changes.Outcome
	if control == model.ChangeControlOff {
		outcome, err = s.Changes.ApplyNow(ctx, who, id, change)
		out.Applied = err == nil
	} else {
		outcome, err = s.Changes.Propose(ctx, who, id, change)
		out.ChangeRequestID = outcome.ID
	}
	if err != nil {
		return EnableResult{}, err
	}
	out.Diff, out.Check = outcome.Diff, outcome.Check
	return out, nil
}

// zoneAndRules reads the zone and its own firewall rules, as the caller.
func (s Service) zoneAndRules(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (action.Record, []rule, error) {
	zone, err := s.Records.Get(ctx, model.Zones, id, who)
	if err != nil {
		return action.Record{}, nil, err
	}
	res, err := s.Records.List(ctx, model.FirewallRules, query.ListInput{
		Limit:   model.LargeMaxListLimit,
		Filters: [][2]string{{model.FieldZoneID, id.String()}},
	}, who)
	if err != nil {
		return action.Record{}, nil, err
	}
	rules := make([]rule, 0, len(res.Data))
	for _, r := range res.Data {
		mode, _ := jx.AsString(r.Data[model.FieldRuleMode])
		if mode == "" {
			mode = model.RuleModeEnforce
		}
		rules = append(rules, rule{
			record: r,
			id:     r.ID.String(),
			mode:   mode,
		})
	}
	return zone.Record, rules, nil
}

// heldBack are the events of the zone's firewall rules that the edge only logged.
func heldBack(zoneID uuid.UUID) map[string]string {
	return map[string]string{
		model.FieldZoneID:      zoneID.String(),
		model.FieldTriggeredBy: model.TriggeredByFirewallRule,
		model.FieldEnforced:    "false",
	}
}

// wouldAct counts, per rule, the requests the edge only logged since since.
func (s Service) wouldAct(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
	since time.Time,
) (map[string]int, error) {
	rows, err := s.group(ctx, who, model.FieldTriggeredByID, heldBack(zoneID), since, maxGroups)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, row := range rows {
		out[row.Group] = row.Count
	}
	return out, nil
}

// detail fills in how many addresses a rule would have acted on and the path it hit most. A
// caller who may not see request data gets neither, and hidden says so.
func (s Service) detail(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
	since time.Time,
	rr *RuleReadiness,
) (hidden bool, err error) {
	filters := heldBack(zoneID)
	filters[model.FieldTriggeredByID] = rr.ID
	addresses, err := s.group(ctx, who, model.FieldSourceIP, filters, since, maxGroups)
	if forbidden(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	paths, err := s.group(ctx, who, model.FieldRequestPath, filters, since, 1)
	if forbidden(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	n := len(addresses)
	rr.Addresses, rr.AddressesCapped = &n, n == maxGroups
	if len(paths) > 0 {
		share := float64(paths[0].Count) / float64(rr.WouldAct)
		rr.TopPath, rr.TopPathShare = &paths[0].Group, &share
	}
	return false, nil
}

// openReports counts, per rule, the open false positive reports of the zone whose request the rule
// matched (found through the report's Ray ID). A caller who may not read reports gets none.
func (s Service) openReports(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
) (map[string]int, bool, error) {
	res, err := s.Records.List(ctx, model.FalsePositives, query.ListInput{
		Limit: maxReports,
		Filters: [][2]string{
			{model.FieldZoneID, zoneID.String()},
			{model.FieldStatus, model.FalsePositiveOpen},
		},
	}, who)
	if forbidden(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	out := map[string]int{}
	for _, report := range res.Data {
		ray, _ := jx.AsString(report.Data[model.FieldRequestID])
		if ray == "" {
			continue
		}
		events, err := s.Records.List(ctx, model.SecurityEvents, query.ListInput{
			Limit: 1,
			Filters: [][2]string{
				{model.FieldZoneID, zoneID.String()},
				{model.FieldRayID, ray},
			},
		}, who)
		if err != nil {
			return nil, false, err
		}
		if len(events.Data) == 0 {
			continue
		}
		if by, _ := jx.AsString(
			events.Data[0].Data[model.FieldTriggeredBy],
		); by != model.TriggeredByFirewallRule {
			continue
		}
		ruleID, _ := jx.AsString(events.Data[0].Data[model.FieldTriggeredByID])
		out[ruleID]++
	}
	return out, false, nil
}

type groupRow struct {
	Group string `json:"group"`
	Count int    `json:"count"`
}

// group counts the events matching filters since since, grouped by field, most first.
func (s Service) group(
	ctx context.Context,
	who *permission.RequestContext,
	field string,
	filters map[string]string,
	since time.Time,
	limit int64,
) ([]groupRow, error) {
	from := since.UTC().Format(time.RFC3339)
	timeField := model.FieldOccurredAt
	raw, err := s.Records.Aggregate(ctx, model.SecurityEvents, query.AggregateSpec{
		GroupBy:   &field,
		TimeField: &timeField,
		Since:     &from,
		Filters:   filters,
		Limit:     &limit,
	}, who)
	if err != nil {
		return nil, err
	}
	rows := make([]groupRow, 0, len(raw))
	for _, r := range raw {
		var row groupRow
		if err := json.Unmarshal(r, &row); err != nil {
			return nil, fmt.Errorf("enforcement: an aggregate row: %w", err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// heldBackDays is the whole days since the earliest known start, never before the rule existed;
// nil when no start is known.
func heldBackDays(starts []*string, created, now time.Time) *int {
	var first time.Time
	for _, s := range starts {
		if s == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, *s)
		if err != nil {
			continue
		}
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	if first.IsZero() {
		return nil
	}
	if first.Before(created) {
		first = created
	}
	days := int(now.Sub(first).Hours() / 24)
	return &days
}

func stringOf(raw json.RawMessage) *string {
	s, ok := jx.AsString(raw)
	if !ok || s == "" {
		return nil
	}
	return &s
}

func forbidden(err error) bool {
	e, ok := action.AsError(err)
	return ok && e.Status == http.StatusForbidden
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
