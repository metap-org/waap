// Layer: APP · record backend. What a config version shows to somebody who only reaches its zone.

package configversion

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

// A version holds the rules and IP lists for every zone too, since they were compiled into this one.
// Somebody who reaches the zone through a role on it or on its group is not shown them (ADR-0059,
// decision 5): the lists below leave sources, and their entries leave compiled.
var commonSources = []string{"globalFirewallRules", "globalIpAccessLists"}

// snapshots are the fields that hold them; asking about one answers as much as showing it.
var snapshots = []string{model.FieldSources, model.FieldCompiled}

// widerRoles is the caller without the roles held on zones and zone groups; narrow is false when
// they hold none.
func widerRoles(rc *permission.RequestContext) (wide *permission.RequestContext, narrow bool) {
	kept := make([]permission.ScopedRole, 0, len(rc.ScopedRoles))
	for _, sr := range rc.ScopedRoles {
		switch sr.ScopeType {
		case model.ScopeZone, model.ScopeZoneGroup, model.ScopeZoneHistory:
			narrow = true
		default:
			kept = append(kept, sr)
		}
	}
	out := *rc
	out.ScopedRoles = kept
	return &out, narrow
}

// hideCommon takes the common rules out of the versions the caller reads only through a zone.
func (b Backend) hideCommon(
	ctx context.Context,
	entity string,
	rc *permission.RequestContext,
	records []action.Record,
) ([]action.Record, error) {
	wide, narrow := widerRoles(rc)
	if entity != model.ConfigVersions || !narrow || len(records) == 0 {
		return records, nil
	}
	ids := make([]uuid.UUID, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	whole := map[uuid.UUID]bool{}
	seen, err := b.Backend.GetMany(ctx, entity, ids, wide)
	if refused, ok := action.AsError(err); ok && refused.Status == http.StatusForbidden {
		seen, err = nil, nil // their other roles read no version at all
	}
	if err != nil {
		return nil, err
	}
	for _, r := range seen {
		whole[r.ID] = true
	}
	out := make([]action.Record, len(records))
	for i, r := range records {
		if !whole[r.ID] {
			r = withoutCommon(r)
		}
		out[i] = r
	}
	return out, nil
}

// withoutCommon is r without the common rules (a copy: the record may be shared). A snapshot that
// cannot be read is left out: what is in it is unknown.
func withoutCommon(r action.Record) action.Record {
	r.Data = maps.Clone(r.Data)
	rawSources, hasSources := r.Data[model.FieldSources]
	rawCompiled, hasCompiled := r.Data[model.FieldCompiled]
	delete(r.Data, model.FieldSources)
	delete(r.Data, model.FieldCompiled)
	if !hasSources {
		return r // without them, which compiled rules are common is unknown
	}
	var sources map[string]json.RawMessage
	if json.Unmarshal(rawSources, &sources) != nil {
		return r
	}
	common := map[string]bool{}
	for _, list := range commonSources {
		var items []struct {
			ID string `json:"id"`
		}
		if raw, ok := sources[list]; ok && json.Unmarshal(raw, &items) != nil {
			return r
		}
		for _, item := range items {
			common[item.ID] = true
		}
		delete(sources, list)
	}
	r.Data[model.FieldSources] = encoded(sources)

	var compiled map[string]json.RawMessage
	if !hasCompiled || json.Unmarshal(rawCompiled, &compiled) != nil {
		return r
	}
	var rules []json.RawMessage
	if raw, ok := compiled["rules"]; ok && json.Unmarshal(raw, &rules) != nil {
		return r
	}
	own := make([]json.RawMessage, 0, len(rules))
	for _, rule := range rules {
		var named struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(rule, &named) == nil && !common[named.ID] {
			own = append(own, rule)
		}
	}
	compiled["rules"] = encoded(own)
	r.Data[model.FieldCompiled] = encoded(compiled)
	return r
}

func encoded(v any) json.RawMessage {
	raw, _ := json.Marshal(v) // raw values: cannot fail
	return raw
}

// refuseAsking refuses a query about a snapshot's content to a caller who may not see all of it.
func refuseAsking(entity string, rc *permission.RequestContext, asked []string) error {
	if _, narrow := widerRoles(rc); entity != model.ConfigVersions || !narrow {
		return nil
	}
	for _, a := range asked {
		for _, field := range snapshots {
			if strings.Contains(strings.ToLower(a), strings.ToLower(field)) {
				return action.Forbidden(
					"Searching what a version holds needs a role in the zone's account.")
			}
		}
	}
	return nil
}

// List reads versions, without the common rules where the caller only reaches the zone.
func (b Backend) List(
	ctx context.Context,
	entity string,
	input query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	var asked []string
	for _, f := range input.Filters {
		asked = append(asked, f[0])
	}
	for _, q := range []*string{input.JQL, input.Sort} {
		if q != nil {
			asked = append(asked, *q)
		}
	}
	if err := refuseAsking(entity, rc, asked); err != nil {
		return action.ListResult{}, err
	}
	res, err := b.Backend.List(ctx, entity, input, rc)
	if err != nil {
		return res, err
	}
	res.Data, err = b.hideCommon(ctx, entity, rc, res.Data)
	return res, err
}

// Aggregate counts versions.
func (b Backend) Aggregate(
	ctx context.Context,
	entity string,
	spec query.AggregateSpec,
	rc *permission.RequestContext,
) ([]json.RawMessage, error) {
	asked := slices.Concat(spec.Metrics, slices.Collect(maps.Keys(spec.Filters)))
	if spec.GroupBy != nil {
		asked = append(asked, *spec.GroupBy)
	}
	if err := refuseAsking(entity, rc, asked); err != nil {
		return nil, err
	}
	return b.Backend.Aggregate(ctx, entity, spec, rc)
}

// Get reads one version.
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
	one, err := b.hideCommon(ctx, entity, rc, []action.Record{res.Record})
	if err != nil {
		return action.GetResult{}, err
	}
	res.Record = one[0]
	return res, nil
}

// GetMany reads the versions among ids.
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
	if records, err = b.hideCommon(ctx, entity, rc, records); err != nil {
		return nil, err
	}
	out := slices.Clone(res)
	for i := range out {
		out[i].Record = records[i]
	}
	return out, nil
}
