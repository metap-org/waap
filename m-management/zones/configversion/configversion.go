// Layer: APP · record backend. How a config version is written.

// Package configversion writes waf.config_versions, the versions of a zone's configuration the
// control plane published to the edge (docs/delivery/management/07-phien-ban-cau-hinh.md). The
// control plane only says what it published: the zone, the content version, the records it compiled
// and the rule-set. This package decides the rest, so no caller can:
//
//   - a publish whose content equals the zone's newest version records nothing (a resync, or the
//     same rule-set published again) and answers that version;
//   - the number is the zone's next one, taken under a lock on the zone so two publishes at once do
//     not race (the unique (zoneId, number) constraint backs it up);
//   - the account is the zone's, the publish time is now;
//   - only the newest Keep versions of a zone are kept.
package configversion

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// DefaultKeep is how many versions of a zone are kept (D7, Q4): CONFIG_VERSIONS_KEPT overrides it.
const DefaultKeep = 100

// Locker serialises the numbering of one zone's versions (the tenant router in production).
type Locker interface {
	WithKeyLock(
		ctx context.Context,
		tenantID uuid.UUID,
		key string,
		fn func(ctx context.Context) error,
	) error
}

// Backend serves waf.config_versions over inner.
type Backend struct {
	action.Backend
	locks Locker
	keep  int
}

var _ action.Backend = Backend{}

// New is the backend; locks may be nil (one process only), keep below 1 means DefaultKeep.
func New(inner action.Backend, locks Locker, keep int) Backend {
	if locks == nil {
		locks = &processLocks{}
	}
	if keep < 1 {
		keep = DefaultKeep
	}
	return Backend{
		Backend: inner,
		locks:   locks,
		keep:    keep,
	}
}

// Create records a published version, or answers the zone's newest one when the content is the same.
func (b Backend) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if entity != model.ConfigVersions {
		return b.Backend.Create(ctx, entity, data, rc, reason)
	}
	raw, _ := jx.AsString(data[model.FieldZoneID])
	zoneID, err := uuid.Parse(raw)
	if err != nil {
		return action.Record{}, action.Invalid(model.FieldZoneID, "not a zone id")
	}
	content, ok := jx.AsFloat(data[model.FieldContentVersion])
	if !ok {
		return action.Record{}, action.Invalid(model.FieldContentVersion, "a number is required")
	}
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return action.Record{}, fmt.Errorf("tenant id: %w", err)
	}
	admin := versions.AsAdmin(rc)

	var out action.Record
	err = b.locks.WithKeyLock(ctx, tenant, "config_versions|"+zoneID.String(),
		func(ctx context.Context) error {
			latest, err := b.newest(ctx, zoneID, admin)
			if err != nil {
				return err
			}
			next := 1
			if latest != nil {
				if same, _ := jx.AsFloat(latest.Data[model.FieldContentVersion]); same == content {
					out = *latest
					return nil
				}
				n, _ := jx.AsFloat(latest.Data[model.FieldVersion])
				next = int(n) + 1
			}
			// The zone is read as the system: the control plane may write versions but need not
			// read every zone's account.
			zone, err := b.Backend.Get(ctx, model.Zones, zoneID, admin)
			if err != nil {
				return err
			}
			row := action.Object{
				model.FieldZoneID:         data[model.FieldZoneID],
				model.FieldContentVersion: data[model.FieldContentVersion],
				model.FieldSources:        data[model.FieldSources],
				model.FieldCompiled:       data[model.FieldCompiled],
				model.FieldVersion:        number(next),
				model.FieldPublishedAt:    jx.String(standard.NowRFC3339()),
			}
			from, err := b.restoredFrom(ctx, zoneID, data[model.FieldContentVersion], admin)
			if err != nil {
				return err
			}
			if from > 0 {
				row[model.FieldRestoredFrom] = number(from)
			}
			if account, ok := zone.Record.Data[model.FieldAccountID]; ok {
				row[model.FieldAccountID] = account
			}
			if out, err = b.Backend.Create(ctx, entity, row, rc, reason); err != nil {
				return err
			}
			return b.prune(ctx, zoneID, next, admin)
		})
	return out, err
}

// Update never lets a client change what was published or how it is numbered: only the rollout
// (rolledOutAt, nodes) may be written after the fact.
func (b Backend) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	expectedVersion int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if entity == model.ConfigVersions {
		kept := action.Object{}
		for _, field := range []string{model.FieldRolledOutAt, model.FieldNodes} {
			if v, ok := data[field]; ok {
				kept[field] = v
			}
		}
		data = kept
	}
	return b.Backend.Update(ctx, entity, id, expectedVersion, data, rc, reason)
}

// newest is the zone's highest-numbered version, or nil.
func (b Backend) newest(
	ctx context.Context,
	zoneID uuid.UUID,
	rc *permission.RequestContext,
) (*action.Record, error) {
	sort := "-" + model.FieldVersion
	got, err := b.Backend.List(ctx, model.ConfigVersions, query.ListInput{
		Limit:   1,
		Sort:    &sort,
		Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
	}, rc)
	if err != nil || len(got.Data) == 0 {
		return nil, err
	}
	return &got.Data[0], nil
}

// restoredFrom is the number of the zone's newest version with this content, or 0: content that
// comes back is a rollback (D4), whether by the action or by undoing an edit by hand.
func (b Backend) restoredFrom(
	ctx context.Context,
	zoneID uuid.UUID,
	content json.RawMessage,
	rc *permission.RequestContext,
) (int, error) {
	sort := "-" + model.FieldVersion
	got, err := b.Backend.List(ctx, model.ConfigVersions, query.ListInput{
		Limit: 1,
		Sort:  &sort,
		Filters: [][2]string{
			{model.FieldZoneID, zoneID.String()},
			{model.FieldContentVersion, string(content)},
		},
	}, rc)
	if err != nil || len(got.Data) == 0 {
		return 0, err
	}
	n, _ := jx.AsFloat(got.Data[0].Data[model.FieldVersion])
	return int(n), nil
}

// prune deletes the zone's versions older than the newest keep; newest is the number just written.
// It runs on every new version, so there is normally one to delete; after Keep was lowered the
// backlog goes a page per new version.
func (b Backend) prune(
	ctx context.Context,
	zoneID uuid.UUID,
	newest int,
	rc *permission.RequestContext,
) error {
	oldestKept := newest - b.keep + 1
	if oldestKept <= 1 {
		return nil
	}
	sort := model.FieldVersion
	page, err := b.Backend.List(ctx, model.ConfigVersions, query.ListInput{
		Limit:   model.DefaultMaxListLimit,
		Sort:    &sort,
		Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
	}, rc)
	if err != nil {
		return err
	}
	for _, old := range page.Data {
		if n, _ := jx.AsFloat(old.Data[model.FieldVersion]); int(n) >= oldestKept {
			return nil
		}
		if _, err := b.Backend.Delete(ctx, model.ConfigVersions, old.ID, old.Version, rc,
			nil); err != nil {
			return err
		}
	}
	return nil
}

func number(n int) json.RawMessage {
	raw, _ := json.Marshal(n)
	return raw
}

// processLocks is the Locker without a database: a mutex per key, in this process only.
type processLocks struct{ m sync.Map }

func (p *processLocks) WithKeyLock(
	ctx context.Context,
	_ uuid.UUID,
	key string,
	fn func(ctx context.Context) error,
) error {
	v, _ := p.m.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	return fn(ctx)
}
