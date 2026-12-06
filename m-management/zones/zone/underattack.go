// Layer: APP · service. Switches a zone's Under Attack mode on and off (UC-50).

// Under Attack mode is the emergency channel (BR-6): no change request, no approval, even under
// change control, and every use is audited. It always ends by itself.

package zone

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
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// How long the mode stays on. Switching it on again moves the end time.
const (
	DefaultUnderAttackHours = 2
	MaxUnderAttackHours     = 72
)

// UnderAttackView is what both operations answer.
type UnderAttackView struct {
	// Until is when the mode ends; nil when it is off.
	Until *time.Time `json:"underAttackUntil"`
}

// EnableUnderAttack switches the mode on for hours (0: DefaultUnderAttackHours).
func (s *Service) EnableUnderAttack(ctx context.Context, who *permission.RequestContext, id uuid.UUID, hours int) (UnderAttackView, error) {
	// 1. A sensible duration.
	if hours == 0 {
		hours = DefaultUnderAttackHours
	}
	if hours < 1 || hours > MaxUnderAttackHours {
		return UnderAttackView{}, crud.NewServiceErrorFields(http.StatusUnprocessableEntity, errcode.ValidationFailed,
			map[string][]string{"hours": {fmt.Sprintf("must be from 1 to %d", MaxUnderAttackHours)}})
	}
	// 2. A zone the caller can read, whose rules they may change.
	zone, err := s.zoneToSwitch(ctx, who, id)
	if err != nil {
		return UnderAttackView{}, err
	}
	// 3. The edge protects active zones only.
	if string(zone.Data[model.FieldStatus]) != fmt.Sprintf("%q", model.ZoneStatusActive) {
		return UnderAttackView{}, crud.NewServiceErrorMsg(http.StatusConflict, model.ErrZoneNotActive,
			"Under Attack mode needs an active zone: the edge only protects those.")
	}
	// 4. Write the end time, and say who did it.
	until := time.Now().UTC().Add(time.Duration(hours) * time.Hour).Truncate(time.Second)
	value, err := json.Marshal(until.Format(time.RFC3339))
	if err != nil {
		return UnderAttackView{}, err
	}
	if err := s.writeUnderAttack(ctx, who, zone, value); err != nil {
		return UnderAttackView{}, err
	}
	return UnderAttackView{Until: &until}, s.audit(ctx, who, "zone.under_attack_enabled", id, map[string]any{"hours": hours, "until": until})
}

// DisableUnderAttack switches the mode off. Switching off what is off does nothing.
func (s *Service) DisableUnderAttack(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (UnderAttackView, error) {
	zone, err := s.zoneToSwitch(ctx, who, id)
	if err != nil {
		return UnderAttackView{}, err
	}
	if raw, ok := zone.Data[model.FieldUnderAttackUntil]; !ok || string(raw) == "null" {
		return UnderAttackView{}, nil
	}
	if err := s.writeUnderAttack(ctx, who, zone, json.RawMessage("null")); err != nil {
		return UnderAttackView{}, err
	}
	return UnderAttackView{}, s.audit(ctx, who, "zone.under_attack_disabled", id, nil)
}

// zoneToSwitch loads the zone as the caller (a zone they cannot read is not theirs to switch) and
// requires the right to change its firewall rules.
func (s *Service) zoneToSwitch(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (crud.RecordDto, error) {
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return crud.RecordDto{}, err
	}
	allowed, err := s.editors.MayEditRules(ctx, id, zone.Data, who)
	if err == nil && !allowed {
		err = crud.NewServiceErrorMsg(http.StatusForbidden, errcode.Forbidden, "You may not change this zone's firewall rules.")
	}
	return zone, err
}

// writeUnderAttack stores the end time, past the checks of Update: clients may not write this field.
// Written as admin: who may switch the mode was decided above, and need not include the right to
// edit the zone itself. The audit entry keeps the caller.
func (s *Service) writeUnderAttack(ctx context.Context, who *permission.RequestContext, zone crud.RecordDto, value json.RawMessage) error {
	_, err := s.store.save(ctx, versions.AsAdmin(who), zone.ID, zone.Version, crud.JsonObject{model.FieldUnderAttackUntil: value}, nil)
	return err
}

// audit adds the caller's entry to the audit trail.
func (s *Service) audit(ctx context.Context, who *permission.RequestContext, name string, id uuid.UUID, detail any) error {
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return err
	}
	unit.AuditEntry(model.Zones, name, id, detail)
	return unit.Close(ctx)
}
