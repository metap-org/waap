// Layer: APP · service. Gives a new zone its Domain.

package zone

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// assignDomain returns data with the zone's domain. domainId is create-only: a zone's domain never
// changes once assigned.
func (s *Service) assignDomain(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
) (action.Object, error) {
	hostname, _ := hostnameOf(data)
	domainID, verified, err := s.domainFor(ctx, who, hostname)
	if err != nil {
		return nil, err
	}
	out := jx.Clone(data)
	out[model.FieldDomainID] = jx.String(domainID.String())
	if verified {
		out[model.FieldVerificationStatus] = jx.String(model.VerificationVerified)
	}
	return out, nil
}

// domainFor looks up (or lazily creates) the Domain row for hostname's apex and returns its id, plus
// whether that domain is already verified (a new zone under it must start verified too: the verify
// action only cascades onto zones that exist at the time).
func (s *Service) domainFor(
	ctx context.Context,
	who *permission.RequestContext,
	hostname string,
) (uuid.UUID, bool, error) {
	apex := rules.ApexDomain(hostname)
	existing, err := s.store.first(ctx, who, model.Domains, model.FieldApexDomain, apex)
	if err != nil {
		return uuid.Nil, false, err
	}
	if existing != nil {
		status, _ := jx.AsString(existing.Data[model.FieldVerificationStatus])
		return existing.ID, status == model.VerificationVerified, nil
	}
	created, err := s.store.records.Create(ctx, model.Domains, action.Object{
		model.FieldApexDomain:         jx.String(apex),
		model.FieldVerificationToken:  jx.String(guard.NewVerificationToken()),
		model.FieldVerificationMethod: jx.String(model.VerificationMethodDNSTxt),
		model.FieldVerificationStatus: jx.String(model.VerificationUnverified),
	}, who, nil)
	if err != nil {
		return uuid.Nil, false, err
	}
	return created.ID, false, nil
}
