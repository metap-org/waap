// Layer: APP · authz. Who may change the firewall rules of a zone, and who may take a zone into an
// account.

package zone

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
)

// RuleEditorCheck says whether the caller may change the firewall rules of a zone in an account.
type RuleEditorCheck interface {
	MayEditRules(
		ctx context.Context,
		zoneID uuid.UUID,
		zone action.Object,
		rc *permission.RequestContext,
	) (bool, error)
}

// RuleEditors asks metap's permission service what it would say about updating a firewall rule of
// the zone: through a system-wide role, or a role held in the zone's account.
type RuleEditors struct{ Permissions *permission.PermissionService }

func (r RuleEditors) MayEditRules(
	ctx context.Context,
	zoneID uuid.UUID,
	zone action.Object,
	rc *permission.RequestContext,
) (bool, error) {
	decision, err := r.Permissions.CanUpdateEntity(ctx, rc, model.FirewallRules)
	if err != nil || !decision.Allowed {
		return false, err
	}
	tenant, err := r.Permissions.ScopedTenant(rc)
	if err != nil {
		return false, err
	}
	snapshot, err := r.Permissions.LoadSnapshot(ctx, tenant, model.FirewallRules)
	if err != nil {
		return false, err
	}
	// A rule of this zone, as far as scopes and record policies look at it.
	rule := permission.JsonObject{model.FieldZoneID: json.RawMessage(fmt.Sprintf("%q", zoneID))}
	if account, ok := zone[model.FieldAccountID]; ok {
		rule[model.FieldAccountID] = account
	}
	return snapshot.CanAccessRecord(
		rc,
		model.FirewallRules,
		entities.FirewallRuleEntity().Scopes,
		"",
		rule,
		permission.ActionUpdate,
		"",
	).Allowed, nil
}

// ZoneCreatorCheck says whether the caller may create a zone in an account: what taking a zone into
// that account by transfer needs (ADR-0058).
type ZoneCreatorCheck interface {
	MayCreateZoneIn(
		ctx context.Context,
		account uuid.UUID,
		rc *permission.RequestContext,
	) (bool, error)
}

// MayCreateZoneIn asks metap's permission service what it would say about creating a zone in the
// account: through a system-wide role, or a role held in that account.
func (r RuleEditors) MayCreateZoneIn(
	ctx context.Context,
	account uuid.UUID,
	rc *permission.RequestContext,
) (bool, error) {
	decision, err := r.Permissions.CanCreateEntity(ctx, rc, model.Zones)
	if err != nil || !decision.Allowed {
		return false, err
	}
	tenant, err := r.Permissions.ScopedTenant(rc)
	if err != nil {
		return false, err
	}
	snapshot, err := r.Permissions.LoadSnapshot(ctx, tenant, model.Zones)
	if err != nil {
		return false, err
	}
	zone := permission.JsonObject{
		model.FieldAccountID: json.RawMessage(fmt.Sprintf("%q", account)),
	}
	return snapshot.CanCreateInScope(
		rc,
		model.Zones,
		entities.ZoneEntity().Scopes,
		zone,
	).Allowed, nil
}
