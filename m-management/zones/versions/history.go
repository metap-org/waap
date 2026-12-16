// Layer: APP · zone history. What a zone had, read from its config versions.

package versions

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// History is what a zone has now and what it had: its records, and what its config versions were
// compiled from. The emergency channel reads it to refuse renewing a temporary rule (BR-6).
type History struct{ Records action.Backend }

// Current is the zone's policy as it stands.
func (h History) Current(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
) (Snapshot, error) {
	snap, _, err := ReadZoneState(ctx, h.Records, zoneID, who)
	return snap, err
}

// sources is the part of a config version's snapshot this package reads.
type sources struct {
	DdosPolicies  []SnapshotItem `json:"ddosPolicies"`
	FirewallRules []SnapshotItem `json:"firewallRules"`
	IPAccessLists []SnapshotItem `json:"ipAccessLists"`
}

// Since is the zone's policy in every config version published since then, newest first.
func (h History) Since(
	ctx context.Context,
	zoneID uuid.UUID,
	since time.Time,
	who *permission.RequestContext,
) ([]Snapshot, error) {
	var out []Snapshot
	sortExpr := "-" + model.FieldVersion
	for offset := int64(0); ; offset += SnapshotPage {
		page, err := h.Records.List(ctx, model.ConfigVersions, query.ListInput{
			Limit:   SnapshotPage,
			Offset:  offset,
			Sort:    &sortExpr,
			Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
		}, AsAdmin(who))
		if err != nil {
			return nil, err
		}
		for _, row := range page.Data {
			raw, _ := jx.AsString(row.Data[model.FieldPublishedAt])
			if at, err := time.Parse(time.RFC3339Nano, raw); err == nil && at.Before(since) {
				return out, nil
			}
			var src sources
			if err := json.Unmarshal(row.Data[model.FieldSources], &src); err != nil {
				return nil, err
			}
			out = append(out, Snapshot{
				model.DdosPolicies:  src.DdosPolicies,
				model.FirewallRules: src.FirewallRules,
				model.IPAccessLists: src.IPAccessLists,
			})
		}
		if int64(len(page.Data)) < SnapshotPage {
			return out, nil
		}
	}
}
