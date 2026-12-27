// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/m-management/zonehistory"
	"github.com/metap-org/waap/model"
)

// ConfigVersionEntity is waf.config_versions: what config-distributor published to the edge for
// one zone, each time the compiled content changed (docs/delivery/management/07-phien-ban-cau-hinh.md,
// D1). The control plane writes it after a publish, with the records it compiled (sources) and the
// rule-set it pushed (compiled); zones/configversion numbers it, takes the zone's account and keeps
// the newest per zone. Who changed what is read from the zone's audit trail, not stored here (D4).
func ConfigVersionEntity() metadata.EntityDefinition {
	return metadata.EntityDefinition{
		Name:      model.ConfigVersions,
		Label:     "Config version",
		TableName: reconciler.TableNameFor(model.ConfigVersions),
		Fields: []metadata.EntityField{
			metadata.RefField(model.FieldZoneID, "Zone", model.Zones, "hostname").Require().Index(),
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			zonehistory.Field(),
			metadata.NewField(model.FieldVersion, "Number", metadata.KindNumber).Require().Sort(),
			// ruleset.ContentVersion of the compiled rule-set: what the edge compares.
			metadata.NewField(model.FieldContentVersion, "Content version", metadata.KindNumber).
				Require(),
			metadata.NewField(model.FieldPublishedAt, "Published at", metadata.KindDatetime).
				Sort(),
			// The zone and every record compiled into it, each with its id and lock version (D2).
			metadata.NewField(model.FieldSources, "Sources", metadata.KindJSON).Require(),
			metadata.NewField(model.FieldCompiled, "Compiled rule-set", metadata.KindJSON).
				Require(),
			// The older version with the same content, when this one brought it back (a rollback,
			// or the same edit undone by hand): zones/configversion finds it.
			metadata.NewField(model.FieldRestoredFrom, "Restored from", metadata.KindNumber),
			// When every live edge node ran it, and how many there were (UC-47, D8).
			metadata.NewField(model.FieldRolledOutAt, "Rolled out at", metadata.KindDatetime),
			metadata.NewField(model.FieldNodes, "Nodes", metadata.KindNumber),
		},
		ListViews: []metadata.EntityListView{{
			Name:  "default",
			Label: "Default",
			Fields: []string{
				model.FieldZoneID,
				model.FieldVersion,
				model.FieldPublishedAt,
				model.FieldRestoredFrom,
				model.FieldRolledOutAt,
				model.FieldNodes,
			},
			Filters: []string{
				model.FieldZoneID,
				model.FieldAccountID,
				model.FieldContentVersion,
			},
			DefaultSort: metadata.Ptr("-" + model.FieldVersion),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		// Restores the zone's own records and traffic settings to what the version was compiled
		// from: applied at once, or proposed as a change request under change control (D5).
		// The writes go through the change's own checks, as the caller.
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldZoneID, "-" + model.FieldVersion}},
		},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionRollback,
				Label:       "Roll back to this version",
				Description: "Restores the zone's rules, DDoS policies, IP lists and traffic settings to this version.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
		},
		// Two publishes at once must not both become "version 5" (zones/configversion also locks).
		UniqueConstraints: []metadata.EntityUniqueConstraint{
			{Fields: []string{model.FieldZoneID, model.FieldVersion}},
		},
		// A role held only inside an account reaches the versions of that account's zones (D10).
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			zonehistory.Scope(),
		},
	}
}

func init() { metadata.SubmitEntity(ConfigVersionEntity) }
