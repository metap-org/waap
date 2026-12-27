// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.firewall_rules — shared rule engine backing WAF custom rules, rate limiting, and IP/geo
// firewall in one entity (ruleType just groups them for UI; matchCondition + action is the same
// evaluate loop for all of them).
//
// matchCondition is deliberately its own JSON grammar, not metap-permission's PolicyCondition —
// no uri.*/header.*/body.* namespace there, and it's missing Contains/Regex/CidrMatch operators.
// Stored as opaque JSON here; the grammar itself and its validation belong to edge-plane/
// control-plane, not this entity definition (see matchcondition.go in this service for the
// save-time validator copy).
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func FirewallRuleEntity() metadata.EntityDefinition {
	// zoneId is nullable since the global ("global") scope feature: zoneId == nil means this
	// rule applies to every zone in the tenant, not just one.
	zoneID := metadata.RefField(model.FieldZoneID, "Zone", model.Zones, "hostname").Index()

	return metadata.EntityDefinition{
		Name:      model.FirewallRules,
		Label:     "Firewall Rule",
		TableName: reconciler.TableNameFor(model.FirewallRules),
		Fields: []metadata.EntityField{
			zoneID,
			// Copied from the zone when the record is created, so a role held inside an account can
			// reach it (a scope is read off the record itself). Empty on a global record.
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			metadata.NewField(model.FieldName, "Name", metadata.KindString).Require().Sort(),
			metadata.NewField(model.FieldPriority, "Priority", metadata.KindNumber).
				Require().
				Sort(),
			metadata.NewField(model.FieldMatchCondition, "Match Condition", metadata.KindJSON).
				Require(),
			// ipFirewall/geoFirewall were removed once waf.ip_access_lists took over IP/CIDR
			// whitelist and blacklist. Geo (country-code) access rules stay expressible as an
			// ordinary ruleType "waf" rule with a matchCondition field of "country".
			metadata.EnumField(model.FieldRuleType, "Rule Type", "waf", "rateLimit").
				Require().
				Index(),
			metadata.NewField(
				model.FieldRateLimitThreshold,
				"Rate Limit Threshold",
				metadata.KindNumber,
			),
			metadata.NewField(
				model.FieldRateLimitWindow,
				"Rate Limit Window (s)",
				metadata.KindNumber,
			),
			metadata.EnumField(model.FieldAction, "Action", "allow", "block", "challenge", "log").
				Require(),
			metadata.NewField(model.FieldEnabled, "Enabled", metadata.KindBoolean).
				Index().
				WithWidget(metadata.WidgetSwitch),
			// A temporary rule (UC-51): the control plane stops compiling it once this time has
			// passed, so it lapses on its own at the next resync. Empty means permanent.
			metadata.NewField(model.FieldExpiresAt, "Expires at", metadata.KindDatetime).Sort(),
			// Staged enforcement (ADR-0053): a logOnly rule only reports what it would do. Empty is
			// enforce. logOnlySince is written by the server when the rule goes to logOnly.
			metadata.EnumField(model.FieldRuleMode, "Mode", model.RuleModeEnforce, model.RuleModeLogOnly).
				Index(),
			metadata.NewField(model.FieldLogOnlySince, "Log only since", metadata.KindDatetime),
		},
		ListViews: []metadata.EntityListView{
			{
				Name:  "default",
				Label: "Default",
				Fields: []string{
					model.FieldZoneID,
					"name",
					"priority",
					"ruleType",
					"action",
					"enabled",
					model.FieldRuleMode,
					"expiresAt",
				},
				Filters: []string{
					model.FieldZoneID,
					"ruleType",
					"enabled",
					model.FieldRuleMode,
				},
				DefaultSort: metadata.Ptr("priority"),
				MaxLimit:    model.LargeMaxListLimit,
			},
		},
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldZoneID, model.FieldPriority}},
		},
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

func init() { metadata.SubmitEntity(FirewallRuleEntity) }
