// Layer: APP · record backend. Who sees what a request carried (UC-09, ADR-0052).

// Package requestdata hides what a visitor's request carried (the client address, the path, a
// reporter's contact) from a caller without the right to see it: the virtual resource
// waf.request_data, action read (F1.2.8, OQ-50). A system-wide admin has it; a role held inside one
// account has it on that account's zones when it is the account's admin or was granted the
// resource there; one held on a zone or a zone group has it on those zones when it was granted; anyone else is granted it in the role editor. Without it, a record keeps its rule
// and action and loses those fields, marked with requestDataMasked; a list or an aggregate may not
// filter or group by them either, which would answer the same question by counting.
//
// It belongs to no domain, so the alerting entities and the analytics read model can both use it.
package requestdata

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

const (
	// Resource and ActionRead are the permission a caller needs to see request data.
	Resource   = "waf.request_data"
	ActionRead = "read"
	// FieldMasked marks a record that lost fields here.
	FieldMasked = "requestDataMasked"
)

func init() {
	permission.DeclareResource(permission.Resource{
		Name:        Resource,
		Description: "What a visitor's request carried: client address, path, a reporter's contact",
		Actions: []permission.ResourceAction{{
			Name:        ActionRead,
			Description: "See the client address and path of requests, and who reported a block",
		}},
	})
}

// masked are the fields each entity hides; an incident's title names the address it correlated.
var masked = map[string][]string{
	model.SecurityEvents: {model.FieldSourceIP, model.FieldRequestPath},
	model.FalsePositives: {model.FieldSourceIP, model.FieldRequestPath, model.FieldReporterContact},
	model.Incidents:      {},
}

// guarded are the fields a caller without the right may not filter, sort, group or search by: the
// hidden ones, and an incident's title, which names an address (sorting by it would also put that
// title in the page cursor).
func guarded(entity string) []string {
	if entity == model.Incidents {
		return []string{model.FieldTitle}
	}
	return masked[entity]
}

// hiddenAddress is what a hidden title says where the address was.
const hiddenAddress = " from … in "

// titleAddress is the address correlate writes into an incident's title (" from <ip> in ").
var titleAddress = regexp.MustCompile(` from \S+ in `)

// Checker is the permission service's resource checks.
type Checker interface {
	CheckResource(
		ctx context.Context,
		rc *permission.RequestContext,
		resource, act string,
	) (permission.PermissionDecision, error)
	CheckResourceIn(
		ctx context.Context,
		rc *permission.RequestContext,
		resource, act string,
		scope permission.ScopeRef,
	) (permission.PermissionDecision, error)
}

// Backend serves inner's records with request data hidden from callers who may not see it.
type Backend struct {
	action.Backend
	zones action.Backend
	perms Checker
}

var _ action.Backend = Backend{}

// New hides request data in what inner answers; zones reads a zone's account (the record service).
func New(inner, zones action.Backend, perms Checker) Backend {
	return Backend{
		Backend: inner,
		zones:   zones,
		perms:   perms,
	}
}

// sight is what one caller may see, worked out once per call.
type sight struct {
	all     bool
	byZone  map[string]bool
	account map[string]bool
	roles   map[string]bool // by the roles held on a zone
}

func (b Backend) sight(
	ctx context.Context,
	rc *permission.RequestContext,
) (*sight, error) {
	d, err := b.perms.CheckResource(ctx, rc, Resource, ActionRead)
	if err != nil {
		return nil, err
	}
	return &sight{
		all:     d.Allowed,
		byZone:  map[string]bool{},
		account: map[string]bool{},
		roles:   map[string]bool{},
	}, nil
}

// learn works out, for the zones not asked about yet, whether the caller sees their request data: by
// a role in the zone's account or on the zone itself. A zone the caller cannot read, or with no account, is hidden.
func (b Backend) learn(
	ctx context.Context,
	rc *permission.RequestContext,
	s *sight,
	zoneIDs []string,
) error {
	var ids []uuid.UUID
	for _, z := range zoneIDs {
		if _, known := s.byZone[z]; known {
			continue
		}
		s.byZone[z] = false
		if id, err := uuid.Parse(z); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := b.zones.GetMany(ctx, model.Zones, ids, rc)
	if err != nil {
		return err
	}
	for _, z := range found {
		account := text(z.Record.Data[model.FieldAccountID])
		if account == "" {
			continue
		}
		seen, known := s.account[account]
		if !known {
			d, err := b.perms.CheckResourceIn(ctx, rc, Resource, ActionRead, permission.ScopeRef{
				Type: model.ScopeAccount,
				ID:   account,
			})
			if err != nil {
				return err
			}
			seen = d.Allowed
			s.account[account] = seen
		}
		if !seen {
			if seen, err = b.seenInZone(ctx, rc, s, z.ID.String()); err != nil {
				return err
			}
		}
		s.byZone[z.ID.String()] = seen
	}
	return nil
}

// seenInZone says whether a role the caller holds on the zone, or on its group (which is a role on
// the zone, ADR-0059), sees request data. The zones of a group carry the same roles, so the answer
// is asked for once per set of roles.
func (b Backend) seenInZone(
	ctx context.Context,
	rc *permission.RequestContext,
	s *sight,
	zone string,
) (bool, error) {
	var roles []string
	for _, sr := range rc.ScopedRoles {
		if sr.ScopeType == model.ScopeZone && sr.ScopeID == zone {
			roles = append(roles, sr.Role)
		}
	}
	if len(roles) == 0 {
		return false, nil
	}
	slices.Sort(roles)
	key := strings.Join(roles, "\x00")
	seen, known := s.roles[key]
	if known {
		return seen, nil
	}
	d, err := b.perms.CheckResourceIn(ctx, rc, Resource, ActionRead, permission.ScopeRef{
		Type: model.ScopeZone,
		ID:   zone,
	})
	if err != nil {
		return false, err
	}
	s.roles[key] = d.Allowed
	return d.Allowed, nil
}

func (s *sight) sees(zoneID string) bool { return s.all || s.byZone[zoneID] }

// hide hides request data in the records whose zone the caller does not see.
func (b Backend) hide(
	ctx context.Context,
	entity string,
	rc *permission.RequestContext,
	records []action.Record,
) ([]action.Record, error) {
	fields, ok := masked[entity]
	if !ok || len(records) == 0 {
		return records, nil
	}
	s, err := b.sight(ctx, rc)
	if err != nil || s.all {
		return records, err
	}
	zoneIDs := make([]string, 0, len(records))
	for _, r := range records {
		zoneIDs = append(zoneIDs, text(r.Data[model.FieldZoneID]))
	}
	if err := b.learn(ctx, rc, s, zoneIDs); err != nil {
		return nil, err
	}
	out := make([]action.Record, len(records))
	for i, r := range records {
		if !s.sees(text(r.Data[model.FieldZoneID])) {
			r = hidden(entity, fields, r)
		}
		out[i] = r
	}
	return out, nil
}

// hidden is r without its request data (a copy: the record may be shared).
func hidden(entity string, fields []string, r action.Record) action.Record {
	r.Data = maps.Clone(r.Data)
	for _, f := range fields {
		delete(r.Data, f)
	}
	if entity == model.Incidents {
		if title := text(r.Data[model.FieldTitle]); title != "" {
			r.Data[model.FieldTitle], _ = json.Marshal(
				titleAddress.ReplaceAllString(title, hiddenAddress),
			)
		}
	}
	r.Data[FieldMasked] = json.RawMessage("true")
	return r
}

// names reports whether any of the asked expressions (a field, a filter key, a metric, a JQL
// query) mentions a guarded field. Deliberately coarse: a value that happens to contain a field
// name is refused too, which costs a 403, never a leak.
func names(asked, fields []string) bool {
	for _, a := range asked {
		a = strings.ToLower(a)
		for _, f := range fields {
			if strings.Contains(a, strings.ToLower(f)) {
				return true
			}
		}
	}
	return false
}

// checkAsked refuses a read that asks about request data unless the caller sees it on every zone,
// or on the one zone the read is limited to.
func (b Backend) checkAsked(
	ctx context.Context,
	entity string,
	rc *permission.RequestContext,
	asked []string,
	zoneFilter string,
) error {
	if !names(asked, guarded(entity)) {
		return nil
	}
	s, err := b.sight(ctx, rc)
	if err != nil || s.all {
		return err
	}
	if zoneFilter != "" {
		if err := b.learn(ctx, rc, s, []string{zoneFilter}); err != nil {
			return err
		}
		if s.sees(zoneFilter) {
			return nil
		}
	}
	return action.Forbidden(
		"Filtering, sorting or grouping by a request's data needs the right to see it.",
	)
}

func (b Backend) List(
	ctx context.Context,
	entity string,
	input query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	var asked []string
	zone := ""
	for _, f := range input.Filters {
		asked = append(asked, f[0])
		if f[0] == model.FieldZoneID {
			zone = f[1]
		}
	}
	for _, q := range []*string{input.JQL, input.Sort, input.Search} {
		if q != nil {
			asked = append(asked, *q)
		}
	}
	// A search has no field name in it: it reads every searchable field, so it counts as asking.
	if input.Search != nil && strings.TrimSpace(*input.Search) != "" {
		asked = append(asked, guarded(entity)...)
	}
	if err := b.checkAsked(ctx, entity, rc, asked, zone); err != nil {
		return action.ListResult{}, err
	}
	res, err := b.Backend.List(ctx, entity, input, rc)
	if err != nil {
		return res, err
	}
	res.Data, err = b.hide(ctx, entity, rc, res.Data)
	return res, err
}

func (b Backend) Aggregate(
	ctx context.Context,
	entity string,
	spec query.AggregateSpec,
	rc *permission.RequestContext,
) ([]json.RawMessage, error) {
	asked := slices.Clone(spec.Metrics)
	if spec.GroupBy != nil {
		asked = append(asked, *spec.GroupBy)
	}
	for f := range spec.Filters {
		asked = append(asked, f)
	}
	if err := b.checkAsked(ctx, entity, rc, asked, spec.Filters[model.FieldZoneID]); err != nil {
		return nil, err
	}
	return b.Backend.Aggregate(ctx, entity, spec, rc)
}

func (b Backend) Get(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	rc *permission.RequestContext,
) (action.GetResult, error) {
	res, err := b.Backend.Get(ctx, entity, id, rc)
	if err != nil {
		return res, err
	}
	one, err := b.hide(ctx, entity, rc, []action.Record{res.Record})
	if err != nil {
		return action.GetResult{}, err
	}
	res.Record = one[0]
	return res, nil
}

func (b Backend) GetMany(
	ctx context.Context,
	entity string,
	ids []uuid.UUID,
	rc *permission.RequestContext,
) ([]action.GetManyResult, error) {
	res, err := b.Backend.GetMany(ctx, entity, ids, rc)
	if err != nil {
		return res, err
	}
	records := make([]action.Record, len(res))
	for i, r := range res {
		records[i] = r.Record
	}
	if records, err = b.hide(ctx, entity, rc, records); err != nil {
		return nil, err
	}
	out := make([]action.GetManyResult, len(res))
	for i, r := range res {
		r.Record = records[i]
		out[i] = r
	}
	return out, nil
}

func (b Backend) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.written(ctx, entity, rc)(b.Backend.Create(ctx, entity, data, rc, reason))
}

func (b Backend) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	data, err := b.writable(ctx, entity, id, data, rc)
	if err != nil {
		return action.Record{}, err
	}
	return b.written(ctx, entity, rc)(b.Backend.Update(ctx, entity, id, version, data, rc, reason))
}

func (b Backend) Transition(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	move action.Move,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	data, err := b.writable(ctx, entity, id, data, rc)
	if err != nil {
		return action.Record{}, err
	}
	return b.written(ctx, entity, rc)(b.Backend.Transition(ctx, entity, id, move, data, rc, reason))
}

func (b Backend) Delete(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.written(ctx, entity, rc)(b.Backend.Delete(ctx, entity, id, version, rc, reason))
}

// writable is data as a caller may write it over record id: one who does not see the record's
// request data changes none of it. An empty value, or the hidden title sent back as it was read,
// is left out so the stored one stays; anything else aimed at a hidden value is refused.
func (b Backend) writable(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	data action.Object,
	rc *permission.RequestContext,
) (action.Object, error) {
	if _, ok := masked[entity]; !ok {
		return data, nil
	}
	touches := slices.ContainsFunc(
		append([]string{model.FieldZoneID}, guarded(entity)...),
		func(f string) bool {
			_, ok := data[f]
			return ok
		},
	)
	if !touches {
		return data, nil
	}
	current, err := b.Backend.Get(ctx, entity, id, rc)
	if err != nil {
		return nil, err
	}
	s, err := b.sight(ctx, rc)
	if err != nil || s.all {
		return data, err
	}
	zone := text(current.Record.Data[model.FieldZoneID])
	if err := b.learn(ctx, rc, s, []string{zone}); err != nil {
		return nil, err
	}
	if s.sees(zone) {
		return data, nil
	}
	// Moving the record to a zone the caller does see would show them what it holds.
	if to, ok := data[model.FieldZoneID]; ok && text(to) != zone {
		return nil, action.Forbidden("Moving this record needs the right to see its request data.")
	}
	out := maps.Clone(data)
	for _, f := range masked[entity] {
		if v, ok := out[f]; ok {
			if text(v) != "" {
				return nil, action.Forbidden("Changing a request's data needs the right to see it.")
			}
			delete(out, f)
		}
	}
	if entity == model.Incidents {
		title := text(out[model.FieldTitle])
		stored := text(current.Record.Data[model.FieldTitle])
		switch {
		case title == titleAddress.ReplaceAllString(stored, hiddenAddress):
			delete(out, model.FieldTitle)
		case strings.Contains(title, hiddenAddress):
			return nil, action.Invalid(model.FieldTitle, "must not carry a hidden address")
		}
	}
	return out, nil
}

// written hides request data in the record a write answers with.
func (b Backend) written(
	ctx context.Context,
	entity string,
	rc *permission.RequestContext,
) func(action.Record, error) (action.Record, error) {
	return func(r action.Record, err error) (action.Record, error) {
		if err != nil {
			return r, err
		}
		one, err := b.hide(ctx, entity, rc, []action.Record{r})
		if err != nil {
			// The write is done; when who may see it cannot be told, it is answered hidden (only an
			// entity with request data asks, so only one can fail here).
			return hidden(entity, masked[entity], r), nil
		}
		return one[0], nil
	}
}

func text(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}
