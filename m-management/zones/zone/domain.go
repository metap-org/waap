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
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// assignDomain returns data with the zone's domain: its account's domain for the hostname's apex
// (ADR-0057). domainId is create-only: a zone's domain never changes once assigned. data already
// holds the zone's account (assignAccount).
func (s *Service) assignDomain(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
) (action.Object, error) {
	hostname, _ := hostnameOf(data)
	account, _ := jx.AsString(data[model.FieldAccountID])
	domainID, verified, err := s.domainFor(ctx, who, hostname, account)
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

// ClaimKey is the unique key of an account's domain for an apex (ADR-0057).
func ClaimKey(account, apex string) string { return account + "/" + apex }

// domainFor looks up (or creates) the account's Domain for hostname's apex and returns its id, plus
// whether that domain is already verified (a new zone under it starts verified too: the verify
// action only cascades onto zones that exist at the time). Both are the system's doing: the caller
// was allowed to create a zone in the account, and a domain is a consequence of that, not a grant;
// another account's domain for the same apex is never seen.
func (s *Service) domainFor(
	ctx context.Context,
	who *permission.RequestContext,
	hostname, account string,
) (uuid.UUID, bool, error) {
	apex := rules.ApexDomain(hostname)
	key := ClaimKey(account, apex)
	system := versions.AsAdmin(who)
	existing, err := s.store.first(ctx, system, model.Domains, model.FieldClaimKey, key)
	if err != nil {
		return uuid.Nil, false, err
	}
	if existing != nil {
		status, _ := jx.AsString(existing.Data[model.FieldVerificationStatus])
		return existing.ID, status == model.VerificationVerified, nil
	}
	created, err := s.store.records.Create(ctx, model.Domains, action.Object{
		model.FieldApexDomain:         jx.String(apex),
		model.FieldAccountID:          jx.String(account),
		model.FieldClaimKey:           jx.String(key),
		model.FieldVerificationToken:  jx.String(guard.NewVerificationToken()),
		model.FieldVerificationMethod: jx.String(model.VerificationMethodDNSTxt),
		model.FieldVerificationStatus: jx.String(model.VerificationUnverified),
	}, system, nil)
	if err != nil {
		return uuid.Nil, false, err
	}
	return created.ID, false, nil
}
