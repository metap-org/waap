// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.ip_access_lists — whitelist/blacklist by IP or CIDR. A separate entity from
// FirewallRule for a clearer, purpose-built API/UI (no matchCondition JSON to author). Geo
// (country-code) access rules stay on FirewallRule — this entity is IP/CIDR only.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func IPAccessListEntity() metadata.EntityDefinition {
	// zoneId is nullable for the same global ("global") reason as FirewallRule.zoneId —
	// nil applies to every zone in the tenant.
	zoneID := metadata.RefField(model.FieldZoneID, "Zone", model.Zones, "hostname").Index()
	typ := metadata.EnumField(model.FieldType, "Type", "whitelist", "blacklist").Require().Index()

	return metadata.EntityDefinition{
		Name:      model.IPAccessLists,
		Label:     "IP Access List",
		TableName: reconciler.TableNameFor(model.IPAccessLists),
		Fields: []metadata.EntityField{
			zoneID,
			// Copied from the zone when the record is created, so a role held inside an account can
			// reach it (a scope is read off the record itself). Empty on a global record.
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			typ,
			// One IP or CIDR per row, validated at save time by guardedbackend's
			// validateIPAccessList. Bulk-add in the portal creates N rows client-side rather
			// than this field taking a list.
			metadata.NewField(model.FieldValue, "IP / CIDR", metadata.KindString).Require(),
			metadata.NewField(model.FieldEnabled, "Enabled", metadata.KindBoolean).
				Index().
				WithWidget(metadata.WidgetSwitch),
			// A temporary entry (an incident mitigation): the control plane stops compiling it
			// once this time has passed, so it lapses on its own at the next resync. Empty means
			// permanent.
			metadata.NewField(model.FieldExpiresAt, "Expires at", metadata.KindDatetime).Sort(),
			// The incident this entry mitigates. A plain string: incidents live in another service.
			metadata.NewField(model.FieldIncidentID, "Incident", metadata.KindString).Index(),
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields:   []string{model.FieldZoneID, "type", "value", "enabled", "expiresAt"},
			Filters:  []string{model.FieldZoneID, "type", "enabled", model.FieldIncidentID},
			MaxLimit: model.LargeMaxListLimit,
		}},
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			metadata.Scope(model.ScopeZone, model.FieldZoneID),
		},
		Audit: &metadata.EntityAuditConfig{
			Enabled: true,
			Parent:  model.FieldZoneID,
		},
	}
}

func init() { metadata.SubmitEntity(IPAccessListEntity) }
