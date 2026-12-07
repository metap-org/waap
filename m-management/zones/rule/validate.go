// Layer: APP · service step. Field checks on what a person typed.

package rule

import (
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// validate checks what a person typed: a rule's match condition, an IP entry's value, an expiry.
func validate(entity string, data action.Object) error {
	switch entity {
	case model.FirewallRules:
		return validateFirewallRule(data)
	case model.IPAccessLists:
		return validateIPAccessList(data)
	}
	return nil
}

func validateFirewallRule(data action.Object) error {
	condition, ok := data[model.FieldMatchCondition]
	if ok && !rules.IsValidMatchCondition(condition) {
		return action.Invalid(model.FieldMatchCondition, "not a recognized rule expression")
	}
	return validateExpiry(data)
}

// validateIPAccessList checks an IP entry's value and expiry.
func validateIPAccessList(data action.Object) error {
	value, ok := jx.AsString(data[model.FieldValue])
	if ok && !rules.IsValidIPOrCIDR(value) {
		return action.Invalid(model.FieldValue, "not a valid IP address or CIDR")
	}
	return validateExpiry(data)
}

// validateExpiry accepts an absent or empty expiresAt, or an RFC 3339 timestamp (a temporary rule or
// IP entry, UC-51); anything else is refused rather than stored as a protection that never lapses.
func validateExpiry(data action.Object) error {
	if raw, ok := jx.AsString(data[model.FieldExpiresAt]); ok && raw != "" {
		if _, err := time.Parse(time.RFC3339, raw); err != nil {
			return action.Invalid(model.FieldExpiresAt, "not a valid timestamp")
		}
	}
	return nil
}
