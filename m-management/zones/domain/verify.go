// Layer: APP · service. Proving a domain's ownership (action verifyDns on waf.domains).

package domain

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// zoneCascadeLimit is how many zones one domain verification cascades its verified status onto.
const zoneCascadeLimit = 100

// VerifyInput is the input of verifyDns. The token looked for is the domain's own: nothing the
// caller sends is compared, so there is no field for it.
type VerifyInput struct {
	// Method is "dnsTxt" (the default) or "httpFile" (UC-21); Host is where the file is fetched
	// from for httpFile: empty, or the domain itself.
	Method string `json:"method"`
	Host   string `json:"host"`
}

// Verification is what verifyDns answers.
type Verification struct {
	Domain            crud.RecordDto `json:"domain"`
	OwnershipVerified bool           `json:"ownershipVerified"`
	Checked           map[string]any `json:"checked"`
}

// Verify is the action waf.domains.verifyDns: domain ownership, proven once per apex domain rather
// than once per zone.
//
// The lookups (DNS, or a file over HTTP) happen first, outside any transaction. On a real match of
// the domain's own verificationToken this marks the domain itself verified and cascades that onto
// every zone under it, writing each zone's own verificationStatus mirror field directly, as one
// step: the domain is never verified without its audit entry and its zones' mirrors.
//
// It writes through the record service directly, not the guards: the cascade writes a mirror field,
// which is not an edit a person makes.
func (s *Service) Verify(ctx context.Context, who *permission.RequestContext, id uuid.UUID, in VerifyInput) (Verification, error) {
	// 1. The domain, as the caller may read it, and what it names.
	got, err := s.records.Get(ctx, model.Domains, id, who)
	if err != nil {
		return Verification{}, err
	}
	domain := got.Record
	apex, _ := jx.AsString(domain.Data[model.FieldApexDomain])
	token, _ := jx.AsString(domain.Data[model.FieldVerificationToken])
	if apex == "" {
		return Verification{}, crud.NewServiceErrorMsg(http.StatusBadRequest, errcode.ValidationFailed, "Domain has no apexDomain.")
	}
	method := in.Method
	if method == "" {
		method = model.VerificationMethodDNSTxt
	}
	// 2. Ask the outside world whether the owner placed the domain's own token.
	proven, checked, err := s.net.CheckOwnership(ctx, method, apex, in.Host, token)
	if err != nil {
		return Verification{}, err
	}
	if !proven {
		return Verification{Domain: domain, Checked: checked}, nil
	}
	// 3. Mark the domain verified, audit it, and mark its zones: one step.
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return Verification{}, err
	}
	var verified crud.RecordDto
	if err := unit.Step(ctx, "verify", func(ctx context.Context) error {
		patch := crud.JsonObject{model.FieldVerificationStatus: jx.String(model.VerificationVerified), model.FieldVerificationMethod: jx.String(method)}
		updated, err := s.records.Update(ctx, model.Domains, id, domain.Version, patch, who, nil)
		if err != nil {
			return err
		}
		verified = updated
		unit.AuditEntry(model.Domains, "domain.ownership_verified", id, map[string]string{"method": method, "apexDomain": apex})
		s.cascadeVerified(ctx, who, id)
		return nil
	}); err != nil {
		return Verification{}, err
	}
	return Verification{Domain: verified, OwnershipVerified: true, Checked: checked}, unit.Close(ctx)
}

// cascadeVerified marks every zone under the domain verified, best-effort per zone: one failing
// zone must not stop the others, and must not undo the domain's own now-verified status.
func (s *Service) cascadeVerified(ctx context.Context, who *permission.RequestContext, domainID uuid.UUID) {
	zones, err := s.records.List(ctx, model.Zones, query.ListInput{Limit: zoneCascadeLimit, Filters: [][2]string{{model.FieldDomainID, domainID.String()}}}, who)
	if err != nil {
		return
	}
	for _, zone := range zones.Data {
		patch := crud.JsonObject{model.FieldVerificationStatus: jx.String(model.VerificationVerified)}
		if _, err := s.records.Update(ctx, model.Zones, zone.ID, zone.Version, patch, who, nil); err != nil {
			slog.Error("domain verified but cascading verificationStatus onto this zone failed",
				"zone_id", zone.ID, "domain_id", domainID, standard.LogError, err)
		}
	}
}
