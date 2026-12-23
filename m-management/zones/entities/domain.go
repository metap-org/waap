// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.domains — the apex domain a Zone (subdomain) hangs off, one per account (ADR-0057).
// Ownership verification (verificationToken/verificationMethod/verificationStatus) lives here:
// proven once per account and apex, and every Zone of that account under it inherits that via
// Zone.verificationStatus, a technical mirror field kept in sync by the verify cascade.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func DomainEntity() metadata.EntityDefinition {
	apexDomain := metadata.NewField(model.FieldApexDomain, "Apex Domain", metadata.KindString).
		Require().
		Index()
	apexDomain.Searchable = metadata.Ptr(true)
	// One domain per account and apex (ADR-0057): two accounts may each prove the same apex.
	claimKey := metadata.NewField(model.FieldClaimKey, "Claim", metadata.KindString).Require()
	claimKey.Unique = metadata.Ptr(true)

	return metadata.EntityDefinition{
		Name:      model.Domains,
		Label:     "Domain",
		TableName: reconciler.TableNameFor(model.Domains),
		Fields: []metadata.EntityField{
			apexDomain,
			// The account that proves it; written by the server when the domain is created
			// (ADR-0057), with claimKey "<accountId>/<apex>".
			metadata.RefField(model.FieldAccountID, "Account", model.Accounts, "name").Index(),
			claimKey,
			// Auto-generated server-side (guardedbackend.resolveDomainID) when a zone's hostname
			// resolves to a new apex domain — never entered by hand.
			metadata.NewField(model.FieldVerificationToken, "Verification Token", metadata.KindString).
				Require(),
			metadata.EnumField(model.FieldVerificationMethod, "Verification Method", model.VerificationMethodDNSTxt, "httpFile").
				Require().
				Index(),
			metadata.EnumField(model.FieldVerificationStatus, "Verification Status", model.VerificationUnverified, model.VerificationVerified).
				Require().
				Index(),
		},
		ListViews: []metadata.EntityListView{
			{
				Name:  "default",
				Label: "Default",
				Fields: []string{
					"apexDomain",
					"verificationStatus",
				},
				// claimKey: the zone service finds its account's domain by it (ADR-0057).
				Filters: []string{
					"apexDomain",
					"verificationStatus",
					model.FieldAccountID,
					model.FieldClaimKey,
				},
				MaxLimit: model.LargeMaxListLimit,
			},
		},
		Audit:  &metadata.EntityAuditConfig{Enabled: true},
		Scopes: []permission.ScopeBinding{metadata.Scope(model.ScopeAccount, model.FieldAccountID)},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionVerifyDNS,
				Label:       "Verify domain ownership",
				Description: "Checks the _waf-verify TXT record and cascades onto the domain's zones.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
		},
	}
}

func init() { metadata.SubmitEntity(DomainEntity) }
