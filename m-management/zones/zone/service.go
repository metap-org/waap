// Layer: APP · service. What happens to a zone, written in the order it happens.

package zone

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// Deps is what the service is built from.
type Deps struct {
	// Records is metap's record service: it checks what the caller may read and write, and writes
	// the audit trail and the outbox with every change.
	Records action.Backend
	// Plans resolves what an account may use; nil means no limits.
	Plans billing.PlanLookup
	// Locks serialises count-then-create for the plan limit; nil means in this process only.
	Locks guard.Locker
	// Editors and Sink are what Under Attack mode needs.
	Editors RuleEditorCheck
	Sink    action.Sink
	// Net is what looks outside: DNS and origins (see checks.go).
	Net netcheck.Config
	// Guarded is the record service with every guard on it, for what must be written like a
	// person's own edit (presets). Nil in the guard chain's own copy of the service.
	Guarded func() *guard.Backend
}

// Service is how a person's change to a zone is written: the HTTP handlers call it, and so do the
// writers in this process that act for a person (change requests) through Backend. What the product
// writes about a zone by itself (verification results, hasConfig) goes to the record service
// directly, since clients may not write those.
type Service struct {
	store   store
	quota   guard.Quota
	editors RuleEditorCheck
	sink    action.Sink
	net     netcheck.Config
	plans   billing.PlanLookup
	guarded func() *guard.Backend
}

func NewService(d Deps) *Service {
	return &Service{
		store: store{records: d.Records},
		quota: guard.Quota{
			Records: d.Records,
			Plans:   d.Plans,
			Locks:   d.Locks,
		},
		editors: d.Editors,
		sink:    d.Sink,
		net:     d.Net,
		plans:   d.Plans,
		guarded: d.Guarded,
	}
}

// Create adds a zone. Without a hostname, nothing is looked up for it and the record service refuses
// it with its own "required field" error.
func (s *Service) Create(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
	reason *string,
) (action.Record, error) {
	var created action.Record
	// 1. The account's plan allows one more zone; the count holds until the zone is written.
	err := s.quota.Within(ctx, model.Zones, data, who, func(ctx context.Context) error {
		data := data
		_, named := hostnameOf(data)
		var err error
		// 2. What the client typed is cleaned and checked.
		if named {
			if data, err = normalizeFields(data); err != nil {
				return err
			}
		}
		// 3. A new zone starts unproved, whatever the client claims.
		if data, err = guard.RefuseOwnershipClaims(model.Zones, data); err != nil {
			return err
		}
		if named {
			// 4. It goes under the domain of its apex, verified if that domain already is.
			if data, err = s.assignDomain(ctx, who, data); err != nil {
				return err
			}
			// 5. And into an open account.
			if data, err = s.assignAccount(ctx, who, data); err != nil {
				return err
			}
		}
		created, err = s.store.insert(ctx, who, data, reason)
		return err
	})
	return created, err
}

// Update changes a zone's fields.
func (s *Service) Update(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	// 1. What the client typed is cleaned and checked.
	data, err := normalizeFields(data)
	if err != nil {
		return action.Record{}, err
	}
	// 2. The proof of ownership is not the client's to change.
	if err := guard.CheckOwnership(ctx, s.store.records, model.Zones, id, data, who); err != nil {
		return action.Record{}, err
	}
	// 3. Under change control, how traffic is handled changes by change request only.
	if err := guard.CheckTrafficSettings(ctx, s.store.records, id, data, who); err != nil {
		return action.Record{}, err
	}
	return s.store.save(ctx, who, id, version, data, reason)
}

// Transition runs a workflow action (activate, pause...). It can carry field values, so what holds
// for them in an update holds here.
func (s *Service) Transition(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	name string,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	if err := guard.CheckOwnership(ctx, s.store.records, model.Zones, id, data, who); err != nil {
		return action.Record{}, err
	}
	if err := guard.CheckTrafficSettings(ctx, s.store.records, id, data, who); err != nil {
		return action.Record{}, err
	}
	return s.store.move(ctx, who, id, name, version, data, reason)
}

// Delete removes a zone nothing points at any more.
func (s *Service) Delete(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	reason *string,
) (action.Record, error) {
	if err := s.refuseIfReferenced(ctx, who, id); err != nil {
		return action.Record{}, err
	}
	return s.store.remove(ctx, who, id, version, reason)
}
