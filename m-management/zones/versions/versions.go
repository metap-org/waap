// Layer: APP · zone state. What a zone's policy is now, read for change requests, rollback and checks.

// Package versions reads a zone's policy as it stands (its DDoS policies, firewall rules and IP
// access lists) and keeps the helpers every writer of it shares. Versions of a zone's configuration
// are the control plane's config versions (zones/configversion); the policy versions this package
// used to record are no longer written (docs/delivery/management/07-phien-ban-cau-hinh.md, D9).
package versions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// versionedEntities are the entities a zone's snapshot holds, in the order they are restored.
var versionedEntities = []string{model.DdosPolicies, model.FirewallRules, model.IPAccessLists}

// SnapshotPage is the page size used to read a zone's rules in full.
const SnapshotPage = 50

// SnapshotItem is one record in a snapshot. Version is the record's own optimistic-lock version
// at read time; it is not stored in the snapshot.
type SnapshotItem struct {
	ID   string        `json:"id"`
	Data action.Object `json:"data"`
}

type Snapshot map[string][]SnapshotItem

// ReadZoneState lists everything a zone's snapshot holds, as rc may see it, plus each record's
// lock version so a restore can update it. uuid.Nil reads the global records, those with no
// zone.
func ReadZoneState(
	ctx context.Context,
	backend action.Backend,
	zoneID uuid.UUID,
	rc *permission.RequestContext,
) (Snapshot, map[string]int32, error) {
	snap := Snapshot{}
	versions := map[string]int32{}
	zone := ""
	if zoneID != uuid.Nil {
		zone = zoneID.String()
	}
	for _, entity := range versionedEntities {
		items := []SnapshotItem{}
		for offset := int64(0); ; offset += SnapshotPage {
			page, err := backend.List(ctx, entity, query.ListInput{
				Limit:  SnapshotPage,
				Offset: offset,
				// An empty value filters for "no zone".
				Filters: [][2]string{{model.FieldZoneID, zone}},
			}, rc)
			if err != nil {
				return nil, nil, err
			}
			for _, r := range page.Data {
				items = append(items, SnapshotItem{
					ID:   r.ID.String(),
					Data: r.Data,
				})
				versions[r.ID.String()] = r.Version
			}
			if int64(len(page.Data)) < SnapshotPage {
				break
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		snap[entity] = items
	}
	return snap, versions, nil
}

// Hash identifies a snapshot's content. It is stable: encoding/json writes map keys in sorted order
// and items are sorted by id.
func Hash(snap Snapshot) (string, error) {
	raw, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	return hashOf(raw), nil
}

func hashOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// AsAdmin is rc with the admin role, for what the system reads and writes on a caller's behalf.
func AsAdmin(rc *permission.RequestContext) *permission.RequestContext {
	admin := *rc
	admin.Roles = []string{permission.RoleAdmin}
	admin.HasRoles = true
	admin.ScopedRoles = nil
	return &admin
}

// ZoneOfRule is the zone a record names, or uuid.Nil for one that applies to every zone.
func ZoneOfRule(data action.Object) uuid.UUID {
	s, ok := jx.AsString(data[model.FieldZoneID])
	if !ok {
		return uuid.Nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func IsVersioned(entity string) bool {
	for _, e := range versionedEntities {
		if e == entity {
			return true
		}
	}
	return false
}

func SyncHasConfig(
	ctx context.Context,
	backend action.Backend,
	zoneID uuid.UUID,
	rc *permission.RequestContext,
) error {
	has := false
	for _, entity := range []string{model.DdosPolicies, model.FirewallRules} {
		page, err := backend.List(ctx, entity, query.ListInput{
			Limit:   jx.ExistenceLimit,
			Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
		}, rc)
		if err != nil {
			return err
		}
		has = has || len(page.Data) > 0
	}
	zone, err := backend.Get(ctx, model.Zones, zoneID, rc)
	if err != nil {
		return err
	}
	if current, _ := jx.AsBool(zone.Record.Data[model.FieldHasConfig]); current == has {
		return nil
	}
	_, err = backend.Update(
		ctx,
		model.Zones,
		zoneID,
		zone.Record.Version,
		action.Object{model.FieldHasConfig: jx.Bool(has)},
		rc,
		nil,
	)
	return err
}
