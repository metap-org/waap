// Layer: APP · service. What happens to a zone, written in the order it happens.

package zone

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
)

// Deps is what the service is built from.
type Deps struct {
	// Records is metap's record service: it checks what the caller may read and write, and writes
	// the audit trail and the outbox with every change.
	Records action.Backend
	Guards  Guards
	// Editors and Sink are what Under Attack mode needs.
	Editors RuleEditorCheck
	Sink    action.Sink
	// Groups judges what puts the zone in a zone group; Roles takes away the roles held on a zone
	// that leaves its account.
	Groups Groups
	Roles  RoleRevoker
	// Creators says who may take a zone into an account (acceptTransfer).
	Creators ZoneCreatorCheck
	// The other modules (ports.go). The copy of the service inside the guard chain only writes, and
	// leaves these nil.
	Net     Network
	Reports Reports
	Presets Presets
	// CDN are the operator's CDN presets (ADR-0054); nil: none, a zone behind a CDN declares its own.
	CDN model.CDNPresetLookup
}

// Service is how a person's change to a zone is written: the HTTP handlers call it, and so do the
// writers in this process that act for a person (change requests) through Backend. What the product
// writes about a zone by itself (verification results, hasConfig) goes to the record service
// directly, since clients may not write those.
type Service struct {
	store    store
	guards   Guards
	editors  RuleEditorCheck
	creators ZoneCreatorCheck
	groups   Groups
	roles    RoleRevoker
	sink     action.Sink
	net      Network
	reports  Reports
	presets  Presets
	cdn      model.CDNPresetLookup
}

func NewService(d Deps) *Service {
	return &Service{
		store:    store{records: d.Records},
		guards:   d.Guards,
		editors:  d.Editors,
		creators: d.Creators,
		groups:   d.Groups,
		roles:    d.Roles,
		sink:     d.Sink,
		net:      d.Net,
		reports:  d.Reports,
		presets:  d.Presets,
		cdn:      d.CDN,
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
	// 0. A zone that names a group goes into the group's account, and takes a place in the group.
	data, group, err := s.placeInGroup(ctx, who, data)
	if err != nil {
		return action.Record{}, err
	}
	if group != uuid.Nil {
		var created action.Record
		err := s.groups.WithRoom(ctx, group, who, func(ctx context.Context) error {
			var err error
			created, err = s.create(ctx, who, data, group, reason)
			return err
		})
		return created, err
	}
	return s.create(ctx, who, data, group, reason)
}

// create writes a zone whose group, if it has one, was checked by placeInGroup.
func (s *Service) create(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
	group uuid.UUID,
	reason *string,
) (action.Record, error) {
	var created action.Record
	// 1. The account's plan allows one more zone; the count holds until the zone is written.
	err := s.guards.WithinQuota(ctx, data, who, func(ctx context.Context) error {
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
		// 4. What it says about a CDN in front of it holds together (ADR-0054).
		if err = s.checkClientIP(nil, data); err != nil {
			return err
		}
		// And about TLS (ADR-0056).
		if err = checkTLS(nil, data); err != nil {
			return err
		}
		if named {
			// 5. It goes into an open account,
			if group == uuid.Nil {
				if data, err = s.assignAccount(ctx, who, data); err != nil {
					return err
				}
			}
			// and under its account's domain for its apex, verified if that domain already is
			// (ADR-0057).
			if data, err = s.assignDomain(ctx, who, data); err != nil {
				return err
			}
		}
		// 6. A zone that starts in monitor has been in it since now.
		data = guard.StampMonitorSince(nil, data, time.Now())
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
	if err := s.guards.CheckChange(ctx, id, data, who); err != nil {
		return action.Record{}, err
	}
	// 3. A removed zone is not changed (ADR-0055). When it went to monitor is the server's to say;
	// what it says about its CDN holds together.
	if data, err = s.beforeChange(ctx, who, id, data); err != nil {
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
	// Removing and restoring are their own actions: they do more than move the status.
	if name == model.ZoneRemove || name == model.ZoneRestore {
		return action.Record{}, action.BadRequest(fmt.Sprintf(
			"Use the %s action: it is more than a status change.", name))
	}
	if err := s.guards.CheckChange(ctx, id, data, who); err != nil {
		return action.Record{}, err
	}
	data, err := s.beforeChange(ctx, who, id, data)
	if err != nil {
		return action.Record{}, err
	}
	return s.store.move(ctx, who, id, name, version, data, reason)
}

// beforeChange returns data with the zone's monitorSince set by the server (ADR-0053), after
// checking the client IP (ADR-0054) and TLS (ADR-0056) settings it leaves the zone with. A removed zone is refused
// (ADR-0055).
func (s *Service) beforeChange(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	data action.Object,
) (action.Object, error) {
	current, err := s.liveZone(ctx, who, id)
	if err != nil {
		return nil, err
	}
	var before action.Object
	if guard.NamesMode(model.Zones, data) || namesClientIP(data) || namesTLS(data) {
		before = current.Data
	}
	if err := s.checkClientIP(before, data); err != nil {
		return nil, err
	}
	if err := checkTLS(before, data); err != nil {
		return nil, err
	}
	return guard.StampMonitorSince(before, data, time.Now()), nil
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
