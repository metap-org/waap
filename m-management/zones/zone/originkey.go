// Layer: APP · service. A new origin lock key (ADR-0051, docs/delivery/management/08-khoa-origin.md).

package zone

import (
	"context"
	"crypto/rand"
	"encoding/base64"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// OriginKeyView is a new origin key, shown this once: the zone keeps it where only the control
// plane reads it.
type OriginKeyView struct {
	// Key is what the origin must find in X-Waf-Origin-Auth.
	Key  string `json:"key"`
	Hint string `json:"hint"`
	// Slot holds the new key; Active is the slot the edge sends now ("" when none).
	Slot   string `json:"slot"`
	Active string `json:"active"`
}

// keySlots pairs each slot with its key and hint fields.
var keySlots = map[string][2]string{
	model.OriginKeySlotA: {model.FieldOriginKeyA, model.FieldOriginKeyAHint},
	model.OriginKeySlotB: {model.FieldOriginKeyB, model.FieldOriginKeyBHint},
}

// NewOriginKey makes a new key in the slot the edge does not send and answers it once. It changes
// nothing the edge does: the origin is told the key first, then the slot is switched, a traffic
// setting and so under the account's change control. A key already waiting in that slot is
// replaced.
func (s *Service) NewOriginKey(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (OriginKeyView, error) {
	// 1. The zone, and which slot is free.
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return OriginKeyView{}, err
	}
	active, _ := jx.AsString(zone.Data[model.FieldOriginKeySlot])
	slot := model.OriginKeySlotA
	if active == model.OriginKeySlotA {
		slot = model.OriginKeySlotB
	}
	// 2. The key: 32 random bytes.
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // crypto/rand never fails on a supported platform
	key := base64.RawURLEncoding.EncodeToString(raw)
	hint := key[len(key)-4:]
	// 3. Kept on the zone; the audit trail sees the hint only.
	fields := keySlots[slot]
	if _, err := s.store.save(ctx, who, id, zone.Version, action.Object{
		fields[0]: jx.String(key),
		fields[1]: jx.String(hint),
	}, nil); err != nil {
		return OriginKeyView{}, err
	}
	return OriginKeyView{
		Key:    key,
		Hint:   hint,
		Slot:   slot,
		Active: active,
	}, nil
}
