// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.incidents — groups related SecurityEvents into 1 SOC-manageable case. See
// docs/02-domain-model.md's Incident section. assignedTo is a plain string (a user id/email), not
// Reference — metap's users live in the platform-level control schema, not as a registered
// EntityDefinition in this app's own MetadataRegistry, so ValidateReferences would reject a
// Reference pointing at it.
//
// zoneId is a plain string too. That dates from when waf.zones was served by another service; the
// domains are one process now, and the field has not been changed since.
//
// The correlation logic that actually creates an Incident from N SecurityEvents is out of this
// entity's/portal's scope — real business logic, not CRUD. This entity is just where the result
// lands.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/m-management/zonehistory"
	"github.com/metap-org/waap/model"
)

func IncidentEntity() metadata.EntityDefinition {
	return metadata.EntityDefinition{
		Name:      model.Incidents,
		Label:     "Incident",
		TableName: reconciler.TableNameFor(model.Incidents),
		Fields: []metadata.EntityField{
			metadata.NewField(model.FieldZoneID, "Zone", metadata.KindString).
				Require().
				Index().
				RefersTo(model.Zones),
			// The zone's account, copied in by zoneaccount on every write: what a role held only inside
			// an account reaches (a scope is read off the record itself).
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			zonehistory.Field(),
			metadata.NewField(model.FieldTitle, "Title", metadata.KindString).Require().Sort(),
			metadata.EnumField(model.FieldSeverity, "Severity", "low", "medium", "high", "critical").
				Require().
				Index(),
			metadata.EnumField(model.FieldStatus, "Status", "open", "acknowledged", "mitigating", "resolved").
				Index(),
			metadata.NewField(model.FieldEventCount, "Event Count", metadata.KindNumber).Sort(),
			metadata.NewField(model.FieldAssignedTo, "Assigned To", metadata.KindString).Index(),
		},
		ListViews: []metadata.EntityListView{{
			Name:   "default",
			Label:  "Default",
			Fields: []string{"title", model.FieldZoneID, "severity", "status", "assignedTo"},
			Filters: []string{
				model.FieldZoneID,
				"severity",
				"status",
				"assignedTo",
				model.FieldAccountID,
			},
			DefaultSort: metadata.Ptr("-createdAt"),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		// A role held only inside an account reaches the incidents of that account's zones.
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldAccountID, "-createdAt"}},
			{Fields: []string{model.FieldZoneID, "-createdAt"}},
		},
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			zonehistory.Scope(),
		},
		Workflow: &metadata.EntityWorkflow{
			StateField:     model.FieldStatus,
			InitialState:   model.IncidentOpen,
			TerminalStates: []string{model.IncidentResolved},
			Transitions: []metadata.WorkflowTransition{
				metadata.Transition(
					model.IncidentAcknowledge,
					model.IncidentOpen,
					model.IncidentAcknowledged,
					"Acknowledge",
				),
				metadata.Transition(
					model.IncidentStartMitigating,
					model.IncidentAcknowledged,
					model.IncidentMitigating,
					"Start Mitigating",
				),
				metadata.Transition(
					model.IncidentResolve,
					model.IncidentMitigating,
					model.IncidentResolved,
					"Resolve",
				),
			},
		},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionCorrelate,
				Label:       "Correlate incidents",
				Description: "Opens incidents for recent events grouped by zone and source IP.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "update",
			},
			{
				Name:        model.ActionClaim,
				Label:       "Take it",
				Description: "Assigns the incident to the caller and acknowledges it if it is still open.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
		},
	}
}

func init() { metadata.SubmitEntity(IncidentEntity) }

// assignedTo is a metap user id (see the entity's own doc comment for why it can't be a
// Reference) — this tells @metap/platform-ui's generic list/detail views to resolve it to an
// email via GET /users instead of showing the raw id.
func incidentFieldDisplayHints() []metadata.FieldDisplayHint {
	return []metadata.FieldDisplayHint{
		{Field: "assignedTo", ResolveVia: metadata.Ptr("users")},
	}
}

func init() { metadata.SubmitFieldDisplayHints(model.Incidents, incidentFieldDisplayHints) }
