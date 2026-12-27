// Layer: APP · entity declaration. How a record that stays behind when its zone is transferred says
// whose zone it is.

// Package zonehistory declares the scope of what happens to a zone: its scans and findings, incidents,
// configuration versions, change requests. They stay with the account they happened in when the zone
// is transferred (ADR-0058, OQ-94), so a role on the zone, given by its new account, must not reach
// them: the scope is the zone within its account, a field metap computes from the two on every
// write. What moves with the zone (its rules) declares the scope model.ScopeZone on zoneId instead.
package zonehistory

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// Field is the computed field; the entity declares accountId and zoneId too. model.ZoneHistoryID
// writes the same form.
func Field() metadata.EntityField {
	f := metadata.NewField(model.FieldZoneKey, "Zone within its account", metadata.KindString).
		Index()
	f.Computed = &metadata.ComputedSpec{
		Expression: "{" + model.FieldAccountID + "}/{" + model.FieldZoneID + "}",
		DependsOn:  []string{model.FieldAccountID, model.FieldZoneID},
	}
	return f
}

// Scope binds a role on a zone to the records Field marks.
func Scope() permission.ScopeBinding {
	return metadata.Scope(model.ScopeZoneHistory, model.FieldZoneKey)
}
