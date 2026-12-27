// Layer: APP · service. Moving a zone to another account (UC-82, ADR-0058).

package zone

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// transferCodePrefix marks a transfer code, so one pasted in the wrong place is recognised.
const transferCodePrefix = "zt_"

// TransferOffer is what offerTransfer answers: the code, shown this once (the zone keeps only its
// hash), and until when it is good. cancelTransfer answers it empty.
type TransferOffer struct {
	Hostname  string `json:"hostname"`
	Code      string `json:"code,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// AcceptTransferInput is acceptTransfer's input: the code the zone's account gave, and the account
// the zone goes into.
type AcceptTransferInput struct {
	Code      string `json:"code"`
	AccountID string `json:"accountId"`
}

// TransferResult is what acceptTransfer did.
type TransferResult struct {
	ZoneID    string `json:"zoneId"`
	Hostname  string `json:"hostname"`
	AccountID string `json:"accountId"`
	// Verified: the account already proved the apex, so the zone stays verified; otherwise it is
	// protected as before but must be verified again by its new account (ADR-0057).
	Verified bool `json:"verified"`
	// MovedPolicy counts the rules, DDoS policies and IP lists that went with the zone.
	MovedPolicy int `json:"movedPolicy"`
	// OriginKeysCleared: the zone had origin keys, now gone (a secret stays with its owner).
	OriginKeysCleared bool `json:"originKeysCleared"`
	CancelledChanges  int  `json:"cancelledChanges"`
	// StoppedSchedules counts the old account's scheduled scans of the zone that no longer run.
	StoppedSchedules int `json:"stoppedSchedules"`
	// DomainReleased: this was the old account's last zone under the apex; its proof was reset.
	DomainReleased bool `json:"domainReleased"`
}

// transferCodeHash is what the zone stores of a code.
func transferCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// noTransfer are the zone's transfer fields cleared.
func noTransfer() action.Object {
	return action.Object{
		model.FieldTransferCodeHash:  json.RawMessage("null"),
		model.FieldTransferExpiresAt: json.RawMessage("null"),
		model.FieldTransferOfferedBy: json.RawMessage("null"),
	}
}

// OfferTransfer is the action offerTransfer: a one-time code, good for ZoneTransferWindowDays, that
// an admin of another account gives back to acceptTransfer to take the zone. The zone's account
// hands the code over however it likes (it is the first of the two confirmations BR-57 asks for).
// A new offer replaces the previous one; the zone is unchanged until the code is used.
func (s *Service) OfferTransfer(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (TransferOffer, error) {
	zone, err := s.liveZone(ctx, who, id)
	if err != nil {
		return TransferOffer{}, err
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw) // crypto/rand never fails on a supported platform
	code := transferCodePrefix + base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().UTC().Add(time.Duration(model.ZoneTransferWindowDays) * 24 * time.Hour)
	out := TransferOffer{
		Hostname:  str(zone.Data, model.FieldHostname),
		Code:      code,
		ExpiresAt: expires.Format(standard.TimestampMillis),
	}
	if _, err := s.store.save(ctx, who, id, zone.Version, action.Object{
		model.FieldTransferCodeHash:  jx.String(transferCodeHash(code)),
		model.FieldTransferExpiresAt: jx.String(out.ExpiresAt),
		model.FieldTransferOfferedBy: jx.String(who.UserID),
	}, nil); err != nil {
		return TransferOffer{}, err
	}
	return out, nil
}

// CancelTransfer is the action cancelTransfer: the code stops working. Nothing offered is nothing
// to cancel, and not an error.
func (s *Service) CancelTransfer(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (TransferOffer, error) {
	zone, err := s.liveZone(ctx, who, id)
	if err != nil {
		return TransferOffer{}, err
	}
	out := TransferOffer{Hostname: str(zone.Data, model.FieldHostname)}
	if str(zone.Data, model.FieldTransferCodeHash) == "" {
		return out, nil
	}
	_, err = s.store.save(ctx, who, id, zone.Version, noTransfer(), nil)
	return out, err
}

// errBadCode is the one answer for a code that matches no zone or has expired: which of the two is
// not the caller's business.
func errBadCode() error {
	return action.NewError(http.StatusNotFound, model.ErrTransferCode,
		"This transfer code is not valid: it may have expired, been cancelled or used already.")
}

// AcceptTransfer is the action acceptTransfer: an admin of the account named in the input (the
// second confirmation) takes the zone the code was made for. In one transaction:
//
//  1. the zone moves to the account, under that account's domain for the apex (made if missing):
//     it stays verified only if that domain is (ADR-0057), and it keeps being protected either way;
//  2. its rules, DDoS policies and IP lists go with it;
//  3. its origin keys are deleted and its origin lock forgotten (BR-57: secrets do not move);
//  4. its pending change requests are cancelled, and the old account's scheduled scans of it stop;
//  5. it leaves its zone group, and the roles held on it alone are taken away (ADR-0059);
//  6. as the old account's last zone under the apex, the old domain's proof is reset.
//
// Its events, scans, findings, incidents, configuration versions and audit trail stay with the old
// account (OQ-94). The zone counts against the new account's plan.
func (s *Service) AcceptTransfer(
	ctx context.Context,
	who *permission.RequestContext,
	in AcceptTransferInput,
) (TransferResult, error) {
	// 1. The code names a zone, and the offer stands.
	code := strings.TrimSpace(in.Code)
	if !strings.HasPrefix(code, transferCodePrefix) {
		return TransferResult{}, errBadCode()
	}
	system := versions.AsAdmin(who)
	found, err := s.store.first(ctx, system, model.Zones, model.FieldTransferCodeHash,
		transferCodeHash(code))
	if err != nil {
		return TransferResult{}, err
	}
	if found == nil {
		return TransferResult{}, errBadCode()
	}
	zone := *found
	expires, err := time.Parse(time.RFC3339, str(zone.Data, model.FieldTransferExpiresAt))
	if err != nil || time.Now().After(expires) {
		return TransferResult{}, errBadCode()
	}
	if err := guard.RefuseRemoved(zone); err != nil {
		return TransferResult{}, err
	}
	// 2. The account it goes into: one the caller can read, open, not the zone's own, and one the
	// caller may create zones in.
	target, err := s.transferTarget(ctx, who, zone, in.AccountID)
	if err != nil {
		return TransferResult{}, err
	}
	hostname := str(zone.Data, model.FieldHostname)
	out := TransferResult{
		ZoneID:    zone.ID.String(),
		Hostname:  hostname,
		AccountID: target.String(),
		OriginKeysCleared: str(zone.Data, model.FieldOriginKeyA) != "" ||
			str(zone.Data, model.FieldOriginKeyB) != "",
	}
	from := str(zone.Data, model.FieldAccountID)
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return TransferResult{}, err
	}
	// 3. The new account's plan allows one more zone; then everything moves at once.
	quota := action.Object{model.FieldAccountID: jx.String(target.String())}
	err = s.guards.WithinQuota(ctx, quota, who, func(ctx context.Context) error {
		return unit.Step(ctx, "transfer", func(ctx context.Context) error {
			return s.moveZone(ctx, who, zone, target, &out)
		})
	})
	if err != nil {
		return TransferResult{}, err
	}
	unit.AuditEntry(model.Zones, "zone.transferred", zone.ID, map[string]any{
		"fromAccountId": from,
		"offeredBy":     str(zone.Data, model.FieldTransferOfferedBy),
		"result":        out,
	})
	return out, unit.Close(ctx)
}

// transferTarget checks the account a zone is to go into.
func (s *Service) transferTarget(
	ctx context.Context,
	who *permission.RequestContext,
	zone action.Record,
	raw string,
) (uuid.UUID, error) {
	target, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, action.Invalid(model.FieldAccountID, "not a valid id")
	}
	if target.String() == str(zone.Data, model.FieldAccountID) {
		return uuid.Nil, action.Conflict(model.ErrTransferSame,
			"The zone is in this account already.")
	}
	account, err := s.store.records.Get(ctx, model.Accounts, target, who)
	if err != nil {
		return uuid.Nil, err
	}
	if str(account.Record.Data, model.FieldStatus) == model.AccountClosed {
		return uuid.Nil, errAccountClosed()
	}
	may, err := s.creators.MayCreateZoneIn(ctx, target, who)
	if err != nil {
		return uuid.Nil, err
	}
	if !may {
		return uuid.Nil, action.Forbidden("Taking a zone into this account needs the right to " +
			"create zones in it.")
	}
	return target, nil
}

// moveZone writes the transfer, inside the caller's step. Everything here is the system's doing:
// the caller confirmed the transfer, and may not read the zone in its old account.
func (s *Service) moveZone(
	ctx context.Context,
	who *permission.RequestContext,
	zone action.Record,
	target uuid.UUID,
	out *TransferResult,
) error {
	system := versions.AsAdmin(who)
	domainID, verified, err := s.domainFor(ctx, who, out.Hostname, target.String())
	if err != nil {
		return err
	}
	out.Verified = verified
	status := model.VerificationUnverified
	if verified {
		status = model.VerificationVerified
	}
	data := noTransfer()
	data[model.FieldAccountID] = jx.String(target.String())
	data[model.FieldDomainID] = jx.String(domainID.String())
	data[model.FieldVerificationStatus] = jx.String(status)
	// The events until now stay with the old account (OQ-94): the new one reads from here on.
	data[model.FieldTransferredAt] = jx.String(time.Now().UTC().Format(standard.TimestampMillis))
	for _, field := range []string{
		model.FieldZoneGroupID, // a group of the old account
		model.FieldOriginKeyA, model.FieldOriginKeyB,
		model.FieldOriginKeyAHint, model.FieldOriginKeyBHint, model.FieldOriginKeySlot,
		model.FieldOriginLock, model.FieldOriginLockCheckedAt, model.FieldOriginLockNote,
	} {
		data[field] = json.RawMessage("null")
	}
	if _, err := s.store.save(ctx, system, zone.ID, zone.Version, data, nil); err != nil {
		return err
	}
	// The roles the old account gave on this zone end with its being theirs.
	if err := s.roles.RevokeOn(ctx, who, model.ScopeZone, zone.ID); err != nil {
		return err
	}
	for _, entity := range zonePolicy {
		n, err := s.reassign(ctx, system, entity, zone.ID, target)
		if err != nil {
			return err
		}
		out.MovedPolicy += n
	}
	if out.CancelledChanges, err = s.cancelPendingChanges(ctx, who, zone.ID); err != nil {
		return err
	}
	if out.StoppedSchedules, err = s.stopScheduledScans(ctx, system, zone.ID); err != nil {
		return err
	}
	out.DomainReleased, err = s.releaseDomain(ctx, who, zone)
	return err
}

// reassign moves every record of entity in the zone to the account.
func (s *Service) reassign(
	ctx context.Context,
	system *permission.RequestContext,
	entity string,
	zoneID, account uuid.UUID,
) (int, error) {
	moved := 0
	for offset := int64(0); ; offset += model.DefaultMaxListLimit {
		page, err := s.store.records.List(ctx, entity, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Offset:  offset,
			Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
		}, system)
		if err != nil {
			return moved, err
		}
		for _, r := range page.Data {
			if str(r.Data, model.FieldAccountID) == account.String() {
				continue
			}
			if _, err := s.store.records.Update(ctx, entity, r.ID, r.Version, action.Object{
				model.FieldAccountID: jx.String(account.String()),
			}, system, nil); err != nil {
				return moved, err
			}
			moved++
		}
		if len(page.Data) < model.DefaultMaxListLimit {
			return moved, nil
		}
	}
}

// stopScheduledScans clears the schedule of the zone's scan jobs: they stay with the old account,
// as history, and must not keep scanning a site that is no longer its own.
func (s *Service) stopScheduledScans(
	ctx context.Context,
	system *permission.RequestContext,
	zoneID uuid.UUID,
) (int, error) {
	stopped := 0
	for offset := int64(0); ; offset += model.DefaultMaxListLimit {
		page, err := s.store.records.List(ctx, model.ScanJobs, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Offset:  offset,
			Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
		}, system)
		if err != nil {
			return stopped, err
		}
		for _, job := range page.Data {
			if str(job.Data, model.FieldSchedule) == "" {
				continue
			}
			if _, err := s.store.records.Update(
				ctx,
				model.ScanJobs,
				job.ID,
				job.Version,
				action.Object{
					model.FieldSchedule: json.RawMessage("null"),
				},
				system,
				nil,
			); err != nil {
				return stopped, err
			}
			stopped++
		}
		if len(page.Data) < model.DefaultMaxListLimit {
			return stopped, nil
		}
	}
}
