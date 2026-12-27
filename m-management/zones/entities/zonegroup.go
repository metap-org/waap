// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.zone_groups — the zones of an account one team looks after (UC-34, ADR-0059). A zone is in at
// most one group. A role held on a group is that role on each zone in it now (zones/zonegroup works
// that out per request), so moving a zone in or out changes who reaches it at once. Zones are put in
// and taken out by the action setZoneGroup only.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func ZoneGroupEntity() metadata.EntityDefinition {
	name := metadata.NewField(model.FieldName, "Name", metadata.KindString).Require().Sort()
	name.Searchable = metadata.Ptr(true)
	return metadata.EntityDefinition{
		Name:      model.ZoneGroups,
		Label:     "Zone group",
		TableName: reconciler.TableNameFor(model.ZoneGroups),
		Fields: []metadata.EntityField{
			name,
			metadata.RefField(model.FieldAccountID, "Account", model.Accounts, "name").
				Require().
				Index(),
			metadata.NewField(model.FieldDescription, "Description", metadata.KindString),
		},
		ListViews: []metadata.EntityListView{{
			Name:        "default",
			Label:       "Default",
			Fields:      []string{model.FieldName, model.FieldAccountID, model.FieldDescription},
			Filters:     []string{model.FieldAccountID, model.FieldName},
			DefaultSort: metadata.Ptr(model.FieldName),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		UniqueConstraints: []metadata.EntityUniqueConstraint{
			{Fields: []string{model.FieldAccountID, model.FieldName}},
		},
		// The group itself, so its people can read its name.
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			metadata.ScopeSelf(model.ScopeZoneGroup),
		},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
	}
}

func init() { metadata.SubmitEntity(ZoneGroupEntity) }
