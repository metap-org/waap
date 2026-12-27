// Layer: APP · declared-action logic. How much policy for every zone a zone is under.

package policy

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// CommonRules counts the rules and IP lists that apply to every zone and are in force now.
type CommonRules struct {
	FirewallRules int `json:"firewallRules"`
	IPAccessLists int `json:"ipAccessLists"`
}

// Common counts them as the system, for a caller who sees the zone: they are told how many there
// are, never what they say (ADR-0059, decision 5).
func (r Reports) Common(
	ctx context.Context,
	who *permission.RequestContext,
) (CommonRules, error) {
	snap, _, err := versions.ReadZoneState(ctx, r.Records, uuid.Nil, versions.AsAdmin(who))
	if err != nil {
		return CommonRules{}, err
	}
	now := time.Now()
	live := func(entity string) int {
		n := 0
		for _, item := range snap[entity] {
			if isOn(item.Data[model.FieldEnabled]) &&
				!expiredAt(item.Data[model.FieldExpiresAt], now) {
				n++
			}
		}
		return n
	}
	return CommonRules{
		FirewallRules: live(model.FirewallRules),
		IPAccessLists: live(model.IPAccessLists),
	}, nil
}
