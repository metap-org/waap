// Layer: APP · shared checks. Keeps the proof of domain ownership out of a client's hands.

package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// The checks below are what the domain service (../domain) and the zone service (../zone) apply to
// what a client may send: the value already stored (a form saves the record back as it read it).

const (
	msgOnlyVerification = "is set by domain verification only"
	msgCannotChange     = "cannot be changed"
	msgComputed         = "is worked out from the zone's rules (syncConfigState)"
	msgOtherDomain      = "must stay under the zone's domain"
	msgUnderAttack      = "is set by the Under Attack mode actions only"
	msgOriginLock       = "is set by checkOriginLock and skipOriginLock only"
	msgTransfer         = "is set by the transfer actions only"
	msgZoneGroup        = "is set by the setZoneGroup action only"
	msgReminders        = "is set by the onboarding reminders only"
)

// transferFields are written by offerTransfer, cancelTransfer and acceptTransfer only (ADR-0058).
var transferFields = []string{
	model.FieldTransferCodeHash,
	model.FieldTransferExpiresAt,
	model.FieldTransferOfferedBy,
	model.FieldTransferredAt,
}

// RefuseOwnershipClaims judges a new domain or zone: it starts unproved. It returns the data to
// write: for a domain with the server's own token, for a zone without a status.
func RefuseOwnershipClaims(entity string, data action.Object) (action.Object, error) {
	if raw, ok := data[model.FieldVerificationStatus]; ok && !unverified(raw) {
		return nil, refuse(
			map[string][]string{model.FieldVerificationStatus: {msgOnlyVerification}},
		)
	}
	if raw, ok := data[model.FieldHasConfig]; ok && entity == model.Zones && !falsy(raw) {
		return nil, refuse(map[string][]string{model.FieldHasConfig: {msgComputed}})
	}
	if raw, ok := data[model.FieldUnderAttackUntil]; ok && entity == model.Zones &&
		string(bytes.TrimSpace(raw)) != "null" {
		return nil, refuse(map[string][]string{model.FieldUnderAttackUntil: {msgUnderAttack}})
	}
	if entity == model.Zones {
		if err := RefuseOriginKeys(data, true); err != nil {
			return nil, err
		}
		for _, field := range transferFields {
			if raw, ok := data[field]; ok && string(bytes.TrimSpace(raw)) != "null" {
				return nil, refuse(map[string][]string{field: {msgTransfer}})
			}
		}
	}
	data = jx.Clone(data)
	if entity == model.Domains {
		// The server picks the token: one chosen by the client could name a TXT value that is
		// already published under _waf-verify.
		data[model.FieldVerificationToken] = jx.String(NewVerificationToken())
		data[model.FieldVerificationStatus] = jx.String(model.VerificationUnverified)
	} else {
		delete(data, model.FieldVerificationStatus)
	}
	return data, nil
}

// protectedFields are the fields of each entity a change to which this guard judges.
var protectedFields = map[string][]string{
	model.Domains: {
		model.FieldVerificationStatus,
		model.FieldVerificationToken,
		model.FieldApexDomain,
		// Whose proof it is (ADR-0057).
		model.FieldAccountID,
		model.FieldClaimKey,
	},
	model.Zones: {
		model.FieldVerificationStatus,
		model.FieldDomainID,
		// A zone's domain is its account's (ADR-0057): moving a zone to another account is the
		// transfer actions (UC-82, ADR-0058), not a plain field change.
		model.FieldAccountID,
		model.FieldHostname,
		model.FieldHasConfig,
		model.FieldUnderAttackUntil,
		model.FieldOriginKeyAHint,
		model.FieldOriginKeyBHint,
		model.FieldOriginLock,
		model.FieldOriginLockCheckedAt,
		model.FieldOriginLockNote,
		model.FieldTransferCodeHash,
		model.FieldTransferExpiresAt,
		model.FieldTransferOfferedBy,
		model.FieldTransferredAt,
		model.FieldZoneGroupID,
		model.FieldOnboardingReminders,
		model.FieldOnboardingRemindedAt,
	},
}

// CheckOwnership judges a change to an existing domain or zone. The record is read only when data names a protected
// field, as the caller, so a record the caller may not read cannot be changed here either.
func CheckOwnership(
	ctx context.Context,
	records action.Backend,
	entity string,
	id uuid.UUID,
	data action.Object,
	rc *permission.RequestContext,
) error {
	var named []string
	for _, field := range protectedFields[entity] {
		if _, ok := data[field]; ok {
			named = append(named, field)
		}
	}
	if len(named) == 0 {
		return nil
	}
	current, err := records.Get(ctx, entity, id, rc)
	if err != nil {
		return err
	}
	stored := current.Record.Data
	fieldErrors := map[string][]string{}
	for _, field := range named {
		next := data[field]
		if sameValue(stored[field], next) {
			continue
		}
		switch field {
		case model.FieldVerificationStatus:
			// A zone that was never verified may have no status stored at all.
			if stored[field] == nil && isString(next, model.VerificationUnverified) {
				continue
			}
			fieldErrors[field] = []string{msgOnlyVerification}
		case model.FieldHasConfig:
			// The other half of what activate checks. Never computed reads as false.
			if falsy(stored[field]) && falsy(next) {
				continue
			}
			fieldErrors[field] = []string{msgComputed}
		case model.FieldUnderAttackUntil:
			fieldErrors[field] = []string{msgUnderAttack}
		case model.FieldOriginKeyAHint, model.FieldOriginKeyBHint:
			fieldErrors[field] = []string{msgOriginKey}
		case model.FieldOriginLock, model.FieldOriginLockCheckedAt, model.FieldOriginLockNote:
			fieldErrors[field] = []string{msgOriginLock}
		case model.FieldTransferCodeHash,
			model.FieldTransferExpiresAt,
			model.FieldTransferOfferedBy,
			model.FieldTransferredAt:
			fieldErrors[field] = []string{msgTransfer}
		case model.FieldOnboardingReminders, model.FieldOnboardingRemindedAt:
			// Never reminded reads as none sent.
			if falsy(stored[field]) && (falsy(next) || string(bytes.TrimSpace(next)) == "0") {
				continue
			}
			fieldErrors[field] = []string{msgReminders}
		case model.FieldZoneGroupID:
			fieldErrors[field] = []string{msgZoneGroup}
		case model.FieldHostname:
			// A zone may be renamed, but only to a name its own domain's proof covers.
			before, _ := jx.AsString(stored[field])
			after, ok := jx.AsString(next)
			if !ok || !strings.EqualFold(rules.ApexDomain(before), rules.ApexDomain(after)) {
				fieldErrors[field] = []string{msgOtherDomain}
			}
		default:
			fieldErrors[field] = []string{msgCannotChange}
		}
	}
	if len(fieldErrors) > 0 {
		return refuse(fieldErrors)
	}
	return nil
}

func refuse(fieldErrors map[string][]string) error {
	return action.InvalidFields(fieldErrors)
}

// NewVerificationToken is a fresh value for a domain's proof of ownership.
func NewVerificationToken() string { return fmt.Sprintf("waf-verify-%s", uuid.New()) }

// unverified reports whether a status a client sent on create claims nothing.
func unverified(raw json.RawMessage) bool {
	return isString(raw, model.VerificationUnverified) || string(bytes.TrimSpace(raw)) == "null"
}

// falsy reports whether a boolean field's value claims nothing: absent, null or false.
func falsy(raw json.RawMessage) bool {
	v := string(bytes.TrimSpace(raw))
	return v == "" || v == "null" || v == "false"
}

func isString(raw json.RawMessage, want string) bool {
	got, ok := jx.AsString(raw)
	return ok && got == want
}

// sameValue compares two JSON scalars; an absent value equals null.
func sameValue(a, b json.RawMessage) bool {
	var x, y any
	if a != nil && json.Unmarshal(a, &x) != nil {
		return false
	}
	if b != nil && json.Unmarshal(b, &y) != nil {
		return false
	}
	switch x.(type) {
	case nil, string, bool, float64:
		return x == y
	}
	return false
}
