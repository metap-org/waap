// Layer: APP · service. How a person's change to a domain is written.

// Package domain is waf.domains written out: routes.go → handler.go → service.go. A domain is the
// apex a customer proves they own; what activating a zone rests on is kept out of a client's hands.
package domain

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// Deps is what the service is built from.
type Deps struct {
	// Records is metap's record service.
	Records action.Backend
	// Net and Sink are what verifying ownership needs (verify.go): the outside world, and the audit trail.
	Net  netcheck.Config
	Sink action.Sink
}

// Service writes domains through metap's record service.
type Service struct {
	records action.Backend
	net     netcheck.Config
	sink    action.Sink
}

func NewService(d Deps) *Service {
	return &Service{
		records: d.Records,
		net:     d.Net,
		sink:    d.Sink,
	}
}

// Create adds a domain. It starts unproved, whatever the client claims, with the server's own token.
func (s *Service) Create(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
	reason *string,
) (action.Record, error) {
	// 1. No claim of ownership; the token is the server's.
	data, err := guard.RefuseOwnershipClaims(model.Domains, data)
	if err != nil {
		return action.Record{}, err
	}
	return s.records.Create(ctx, model.Domains, data, who, reason)
}

// Update changes a domain's fields.
func (s *Service) Update(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	// 1. The proof of ownership is not the client's to change.
	if err := guard.CheckOwnership(ctx, s.records, model.Domains, id, data, who); err != nil {
		return action.Record{}, err
	}
	return s.records.Update(ctx, model.Domains, id, version, data, who, reason)
}

// Transition runs a workflow action. It can carry field values, so what holds for them in an update holds here.
func (s *Service) Transition(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	name string,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	if err := guard.CheckOwnership(ctx, s.records, model.Domains, id, data, who); err != nil {
		return action.Record{}, err
	}
	return s.records.Transition(ctx, model.Domains, id, name, version, data, who, reason)
}

// Delete removes a domain.
func (s *Service) Delete(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	reason *string,
) (action.Record, error) {
	return s.records.Delete(ctx, model.Domains, id, version, who, reason)
}

// Backend is the service for a caller that holds a crud.RecordBackend: route waf.domains to it.
func (s *Service) Backend() action.Backend {
	return backend{
		Backend: s.records,
		domains: s,
	}
}

type backend struct {
	action.Backend
	domains *Service
}

func (b backend) Create(
	ctx context.Context,
	_ string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.domains.Create(ctx, rc, data, reason)
}

func (b backend) Update(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.domains.Update(ctx, rc, id, version, data, reason)
}

func (b backend) Transition(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	verb string,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.domains.Transition(ctx, rc, id, verb, version, data, reason)
}
