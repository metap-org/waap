// Layer: APP · service. Whether a zone's origin still answers without the edge (UC-30, ADR-0051).

package zone

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// maxSkipNote bounds the reason a person gives for leaving the origin open.
const maxSkipNote = 500

// OriginLockView is what checkOriginLock found.
type OriginLockView struct {
	// State is model.OriginLock*: exposed, locked or edgeRefused.
	State string `json:"state"`
	// WithoutKey is the request a stranger would make; WithKey the edge's, when the zone has a key.
	WithoutKey map[string]any `json:"withoutKey"`
	WithKey    map[string]any `json:"withKey,omitempty"`
}

// CheckOriginLock asks the origin twice from this service, which is not the edge: without the
// zone's key it must refuse (403 or 401, or not answer at all: an origin locked to the edge's
// addresses), and with the key, when the zone has one, it must answer as usual. The result is kept
// on the zone. A dev setup that runs this service from an address the origin allows reads as
// exposed: the check is only as good as where it runs from.
func (s *Service) CheckOriginLock(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (OriginLockView, error) {
	// 1. The zone, its origin and the key the edge sends.
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return OriginLockView{}, err
	}
	spec := netcheck.OriginSpecOf(zone.Data)
	if spec.Address == "" {
		return OriginLockView{}, action.BadRequest("Zone has no origin address.")
	}
	if spec.HostHeader == "" {
		spec.HostHeader, _ = jx.AsString(zone.Data[model.FieldHostname])
	}
	key := keyInUse(zone.Data)
	// 2. A stranger's request, then the edge's.
	view := OriginLockView{
		State:      model.OriginLockLocked,
		WithoutKey: s.net.ProbeOrigin(ctx, spec),
	}
	if accepted(view.WithoutKey) {
		view.State = model.OriginLockExposed
	} else if key != "" {
		spec.AuthKey = key
		view.WithKey = s.net.ProbeOrigin(ctx, spec)
		if !accepted(view.WithKey) {
			view.State = model.OriginLockEdgeRefused
		}
	}
	// 3. Kept on the zone.
	_, err = s.store.save(ctx, who, id, zone.Version, action.Object{
		model.FieldOriginLock:          jx.String(view.State),
		model.FieldOriginLockCheckedAt: jx.String(standard.NowRFC3339()),
		model.FieldOriginLockNote:      []byte("null"),
	}, nil)
	return view, err
}

// keyInUse is the key of the slot the edge sends, "" when none.
func keyInUse(data action.Object) string {
	slot, _ := jx.AsString(data[model.FieldOriginKeySlot])
	fields, ok := keySlots[slot]
	if !ok {
		return ""
	}
	key, _ := jx.AsString(data[fields[0]])
	return key
}

// accepted is whether an origin answered a probe as it answers a visitor: it answered, and did not
// refuse (401, 403).
func accepted(answer map[string]any) bool {
	if reachable, _ := answer["reachable"].(bool); !reachable {
		return false
	}
	status, _ := answer["status"].(int)
	return status != http.StatusUnauthorized && status != http.StatusForbidden
}

// SkipOriginLockInput is why the origin stays open.
type SkipOriginLockInput struct {
	Note string `json:"note"`
}

// SkipOriginLock records that a person chose to leave the origin open, and why (UC-30). The next
// check replaces it.
func (s *Service) SkipOriginLock(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in SkipOriginLockInput,
) (OriginLockView, error) {
	note := strings.TrimSpace(in.Note)
	if note == "" || len(note) > maxSkipNote {
		return OriginLockView{}, action.Invalid("note",
			"Say why the origin stays open (at most 500 characters).")
	}
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return OriginLockView{}, err
	}
	_, err = s.store.save(ctx, who, id, zone.Version, action.Object{
		model.FieldOriginLock:          jx.String(model.OriginLockSkipped),
		model.FieldOriginLockCheckedAt: jx.String(standard.NowRFC3339()),
		model.FieldOriginLockNote:      jx.String(note),
	}, nil)
	return OriginLockView{State: model.OriginLockSkipped}, err
}

// OriginLockGuide is the header the edge sends and the addresses it comes from.
func (s *Service) OriginLockGuide(
	context.Context,
	*permission.RequestContext,
) (netcheck.LockGuide, error) {
	return s.net.LockGuide(), nil
}
