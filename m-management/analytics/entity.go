// Package analytics is Management's side of the Analytics plane boundary (ADR-0001): a client
// for its query API, and a read-only crud.RecordBackend that lets management-service serve
// waf.security_events from it exactly as it serves any other entity — so the portal's existing
// list/aggregate calls keep working with the data living in ClickHouse instead of Postgres.
//
// waf.security_events is a READ MODEL here, not a stored entity: no service reconciles a table
// for it and nothing in Management can write one. Events are written by control-plane straight
// into the Analytics plane. This definition only describes the shape (fields, labels, list view,
// filters) for the service's metadata (app.ExternalEntities) and the portal.
//
// Every call forwards the caller's own token; Analytics re-verifies it and scopes by its tenant.
package analytics

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"

	"github.com/metap-org/waap/model"
)

// SecurityEvents is the read-model entity name.
const SecurityEvents = model.SecurityEvents

// SecurityEventEntity: same fields and list view the Postgres-backed entity had, so the portal
// and the REST API see no change. zoneId/triggeredById stay plain strings (no reference
// field), as before: zones live in another service and a rule id points at one of two entities.
func SecurityEventEntity() metadata.EntityDefinition {
	name := metadata.NewField(model.FieldTriggeredByName, "Triggered By Name", metadata.KindString)
	return metadata.EntityDefinition{
		Name:  SecurityEvents,
		Label: "Security Event",
		// The registry requires a schema-qualified table name. It is nominal: nothing ever
		// reconciles this entity, so no such Postgres table exists — the data is in ClickHouse.
		TableName: "analytics.security_events",
		Fields: []metadata.EntityField{
			metadata.NewField(model.FieldZoneID, "Zone", metadata.KindString).
				Require().
				Index().
				RefersTo(model.Zones),
			metadata.EnumField(
				model.FieldTriggeredBy,
				"Triggered By",
				model.TriggeredByDDoSPolicy,
				model.TriggeredByFirewallRule,
				model.TriggeredByUnderAttack,
				model.TriggeredByCDNOnly,
			).
				Require().
				Index(),
			metadata.NewField(model.FieldTriggeredByID, "Triggered By Id", metadata.KindString).
				Require(),
			name,
			metadata.EnumField(model.FieldAction, "Action", "logged", "challenged", "blocked").
				Require().
				Index(),
			metadata.NewField(model.FieldSourceIP, "Source IP", metadata.KindString).
				Require().
				Index(),
			metadata.NewField(model.FieldRequestPath, "Request Path", metadata.KindString).
				Require(),
			// The id the edge showed a blocked or challenged visitor; a report of a mistaken block
			// names it (waf.false_positive_reports.requestId). Absent on older events.
			metadata.NewField(model.FieldRayID, "Ray ID", metadata.KindString).Index(),
			// Whether the edge applied the action (ADR-0053): false when monitor mode or a log-only
			// rule held it back. Absent on events from before the edge said.
			metadata.NewField(model.FieldEnforced, "Enforced", metadata.KindBoolean).Index(),
			metadata.NewField(model.FieldOccurredAt, "Occurred At", metadata.KindDatetime).
				Require().
				Index().
				Sort(),
		},
		ListViews: []metadata.EntityListView{
			{
				Name:  "default",
				Label: "Default",
				Fields: []string{
					model.FieldZoneID,
					model.FieldTriggeredByName,
					model.FieldAction,
					model.FieldSourceIP,
					model.FieldRequestPath,
					model.FieldOccurredAt,
				},
				Filters: []string{
					model.FieldZoneID,
					model.FieldTriggeredBy,
					model.FieldTriggeredByID,
					model.FieldAction,
					model.FieldSourceIP,
					model.FieldRayID,
					model.FieldEnforced,
				},
				DefaultSort: metadata.Ptr("-occurredAt"),
				MaxLimit:    model.DefaultMaxListLimit,
			},
		},
		// Analytics knows zones only; a role held in an account is read through zoneaccount.ByZone.
		Scopes: []permission.ScopeBinding{metadata.Scope(model.ScopeZone, model.FieldZoneID)},
	}
}
