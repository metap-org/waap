// Layer: APP · action. Switches a zone's Under Attack mode on and off (UC-50).

// Under Attack mode is the emergency channel (BR-6): no change request, no approval, even under
// change control, and every use is audited. It always ends by itself.

package zones

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// How long the mode stays on. Switching it on again moves the end time.
const (
	DefaultUnderAttackHours = 2
	MaxUnderAttackHours     = 72
)

// RuleEditorCheck says whether the caller may change the firewall rules of a zone in an account.
type RuleEditorCheck interface {
	MayEditRules(ctx context.Context, zoneID uuid.UUID, zone crud.JsonObject, rc *permission.RequestContext) (bool, error)
}

// RuleEditors asks metap's permission service what it would say about updating a firewall rule of
// the zone: through a tenant-wide role, or a role held in the zone's account.
type RuleEditors struct{ Permissions *permission.PermissionService }

func (r RuleEditors) MayEditRules(ctx context.Context, zoneID uuid.UUID, zone crud.JsonObject, rc *permission.RequestContext) (bool, error) {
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
	return snapshot.CanAccessRecord(rc, model.FirewallRules, entities.FirewallRuleEntity().Scopes, "", rule, permission.ActionUpdate, "").Allowed, nil
}

// UnderAttackView is what both actions answer.
type UnderAttackView struct {
	// Until is when the mode ends; nil when it is off.
	Until *time.Time `json:"underAttackUntil"`
}

type enableUnderAttackIn struct {
	// Hours the mode stays on; 0 means DefaultUnderAttackHours.
	Hours int `json:"hours"`
}

// EnableUnderAttack is the action waf.zones.enableUnderAttack.
func EnableUnderAttack(gate RuleEditorCheck) action.Action {
	return action.Custom(model.Zones, model.ActionEnableUnderAttack,
		func(ctx context.Context, a *action.Ctx) (any, error) {
			var in enableUnderAttackIn
			if err := a.Decode(&in); err != nil {
				return nil, err
			}
			if in.Hours == 0 {
				in.Hours = DefaultUnderAttackHours
			}
			if in.Hours < 1 || in.Hours > MaxUnderAttackHours {
				return nil, crud.NewServiceErrorFields(http.StatusUnprocessableEntity, errcode.ValidationFailed,
					map[string][]string{"hours": {fmt.Sprintf("must be from 1 to %d", MaxUnderAttackHours)}})
			}
			if err := authorizeUnderAttack(ctx, a, gate); err != nil {
				return nil, err
			}
			if status, _ := a.Current.Data[model.FieldStatus]; string(status) != fmt.Sprintf("%q", model.ZoneStatusActive) {
				return nil, crud.NewServiceErrorMsg(http.StatusConflict, model.ErrZoneNotActive,
					"Under Attack mode needs an active zone: the edge only protects those.")
			}
			until := time.Now().UTC().Add(time.Duration(in.Hours) * time.Hour).Truncate(time.Second)
			value, err := json.Marshal(until.Format(time.RFC3339))
			if err != nil {
				return nil, err
			}
			if err := writeUnderAttack(ctx, a, value); err != nil {
				return nil, err
			}
			a.Audit("zone.under_attack_enabled", a.ID, map[string]any{"hours": in.Hours, "until": until})
			return UnderAttackView{Until: &until}, nil
		})
}

// DisableUnderAttack is the action waf.zones.disableUnderAttack. Switching off what is off does nothing.
func DisableUnderAttack(gate RuleEditorCheck) action.Action {
	return action.Custom(model.Zones, model.ActionDisableUnderAttack,
		func(ctx context.Context, a *action.Ctx) (any, error) {
			if err := authorizeUnderAttack(ctx, a, gate); err != nil {
				return nil, err
			}
			if raw, ok := a.Current.Data[model.FieldUnderAttackUntil]; !ok || string(raw) == "null" {
				return UnderAttackView{}, nil
			}
			if err := writeUnderAttack(ctx, a, json.RawMessage("null")); err != nil {
				return nil, err
			}
			a.Audit("zone.under_attack_disabled", a.ID, nil)
			return UnderAttackView{}, nil
		})
}

// authorizeUnderAttack loads the zone as the caller (a zone they cannot read is not theirs to
// switch) and requires the right to change its firewall rules.
func authorizeUnderAttack(ctx context.Context, a *action.Ctx, gate RuleEditorCheck) error {
	if err := a.LoadRecord(ctx, nil); err != nil {
		return err
	}
	allowed, err := gate.MayEditRules(ctx, a.ID, a.Current.Data, a.RC)
	if err != nil || allowed {
		return err
	}
	return crud.NewServiceErrorMsg(http.StatusForbidden, errcode.Forbidden, "You may not change this zone's firewall rules.")
}

// writeUnderAttack stores the end time. Written as admin: who may switch the mode was decided
// above, and need not include the right to edit the zone itself. The audit entry keeps the caller.
func writeUnderAttack(ctx context.Context, a *action.Ctx, value json.RawMessage) error {
	_, err := a.Records.Update(ctx, model.Zones, a.ID, a.Current.Version,
		crud.JsonObject{model.FieldUnderAttackUntil: value}, versions.AsAdmin(a.RC), nil)
	return err
}
