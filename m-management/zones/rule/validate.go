// Layer: APP · service step. Field checks on what a person typed.

package rule

import (
	"time"

	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// validate checks what a person typed: a rule's match condition, an IP entry's value, an expiry.
func validate(entity string, data crud.JsonObject) error {
	switch entity {
	case model.FirewallRules:
		return validateFirewallRule(data)
	case model.IPAccessLists:
		return validateIPAccessList(data)
	}
	return nil
}

func validateFirewallRule(data crud.JsonObject) error {
	condition, ok := data[model.FieldMatchCondition]
	if ok && !rules.IsValidMatchCondition(condition) {
		return crud.NewServiceErrorFields(422, errcode.ValidationFailed,
			map[string][]string{model.FieldMatchCondition: {"not a recognized rule expression"}})
	}
	return validateExpiry(data)
}

// validateIPAccessList checks an IP entry's value and expiry.
func validateIPAccessList(data crud.JsonObject) error {
	value, ok := jx.AsString(data[model.FieldValue])
	if ok && !rules.IsValidIPOrCIDR(value) {
		return crud.NewServiceErrorFields(422, errcode.ValidationFailed,
			map[string][]string{model.FieldValue: {"not a valid IP address or CIDR"}})
	}
	return validateExpiry(data)
}

// validateExpiry accepts an absent or empty expiresAt, or an RFC 3339 timestamp (a temporary rule or
// IP entry, UC-51); anything else is refused rather than stored as a protection that never lapses.
func validateExpiry(data crud.JsonObject) error {
	if raw, ok := jx.AsString(data[model.FieldExpiresAt]); ok && raw != "" {
		if _, err := time.Parse(time.RFC3339, raw); err != nil {
			return crud.NewServiceErrorFields(422, errcode.ValidationFailed,
				map[string][]string{model.FieldExpiresAt: {"not a valid timestamp"}})
		}
	}
	return nil
}
