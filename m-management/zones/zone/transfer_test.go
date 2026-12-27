package zone_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// transferScene is a zone of account `from`, under from's verified domain, with origin keys, some
// policy, a draft change request and a scheduled scan; and an open account `to`.
type transferScene struct {
	from, to, domain           uuid.UUID
	rule, ddos, list, draft    uuid.UUID
	scheduled, unscheduledScan uuid.UUID
}

func (f *fixture) transferScene() transferScene {
	s := transferScene{
		from:            uuid.New(),
		to:              uuid.New(),
		domain:          uuid.New(),
		rule:            uuid.New(),
		ddos:            uuid.New(),
		list:            uuid.New(),
		draft:           uuid.New(),
		scheduled:       uuid.New(),
		unscheduledScan: uuid.New(),
	}
	f.records.Store(model.Accounts, s.from, map[string]any{"name": "Seller", "status": "open"})
	f.records.Store(model.Accounts, s.to, map[string]any{"name": "Buyer", "status": "open"})
	f.records.Store(model.Domains, s.domain, map[string]any{
		"apexDomain":         "example.com",
		"accountId":          s.from.String(),
		"claimKey":           zone.ClaimKey(s.from.String(), "example.com"),
		"verificationStatus": model.VerificationVerified,
		"verificationToken":  "old-token",
	})
	f.store(map[string]any{
		"hostname":           "shop.example.com",
		"status":             model.ZoneStatusActive,
		"accountId":          s.from.String(),
		"domainId":           s.domain.String(),
		"verificationStatus": model.VerificationVerified,
		"originKeyA":         "secret-a",
		"originKeyAHint":     "et-a",
		"originKeySlot":      model.OriginKeySlotA,
		"originLock":         model.OriginLockLocked,
	})
	for id, entity := range map[uuid.UUID]string{
		s.rule: model.FirewallRules,
		s.ddos: model.DdosPolicies,
		s.list: model.IPAccessLists,
	} {
		f.records.Store(entity, id, map[string]any{
			"zoneId":    f.id.String(),
			"accountId": s.from.String(),
		})
	}
	f.records.Store(model.ChangeRequests, s.draft, map[string]any{
		"zoneId": f.id.String(),
		"status": model.ChangeDraft,
	})
	f.records.Store(model.ScanJobs, s.scheduled, map[string]any{
		"zoneId":    f.id.String(),
		"accountId": s.from.String(),
		"schedule":  "0 3 * * *",
	})
	f.records.Store(model.ScanJobs, s.unscheduledScan, map[string]any{
		"zoneId":    f.id.String(),
		"accountId": s.from.String(),
	})
	return s
}

func (f *fixture) offer(t *testing.T) string {
	t.Helper()
	offer, err := f.OfferTransfer(t.Context(), f.who, f.id)
	require.NoError(t, err)
	return offer.Code
}

func (f *fixture) field(id uuid.UUID, name string) string {
	var v string
	_ = json.Unmarshal(f.records.Stored[id].Data[name], &v)
	return v
}

func TestAnOfferIsAOneTimeCodeTheZoneKeepsOnlyTheHashOf(t *testing.T) {
	f := newFixture(t)
	f.transferScene()

	offer, err := f.OfferTransfer(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, "shop.example.com", offer.Hostname)
	assert.Regexp(t, `^zt_[A-Za-z0-9_-]{32}$`, offer.Code)
	expires, err := time.Parse(time.RFC3339, offer.ExpiresAt)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(7*24*time.Hour), expires, time.Minute)

	stored := f.records.Stored[f.id].Data
	assert.NotContains(t, string(stored["transferCodeHash"]), offer.Code)
	assert.Len(t, f.field(f.id, "transferCodeHash"), 64, "a SHA-256 in hex")
	assert.Equal(t, f.who.UserID, f.field(f.id, "transferOfferedBy"))

	again := f.offer(t)
	assert.NotEqual(t, offer.Code, again, "a new offer replaces the old code")
}

func TestCancellingAnOfferMakesTheCodeUseless(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	code := f.offer(t)

	_, err := f.CancelTransfer(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Empty(t, f.field(f.id, "transferCodeHash"))

	_, err = f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	wantStatus(t, 404, err)

	writes := len(f.records.Writes)
	_, err = f.CancelTransfer(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Len(t, f.records.Writes, writes, "nothing offered, nothing written")
}

func TestARemovedZoneIsNotOffered(t *testing.T) {
	f := newFixture(t)
	f.removed(time.Now())
	_, err := f.OfferTransfer(t.Context(), f.who, f.id)
	wantStatus(t, 409, err)
}

func TestAcceptingMovesTheZoneWithItsPolicyAndWithoutItsSecrets(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	code := f.offer(t)
	f.quotaAllows()

	out, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      " " + code + " ",
		AccountID: s.to.String(),
	})
	require.NoError(t, err)

	assert.Equal(t, s.to.String(), out.AccountID)
	assert.False(t, out.Verified, "the buyer never proved example.com")
	assert.Equal(t, 3, out.MovedPolicy)
	assert.True(t, out.OriginKeysCleared)
	assert.Equal(t, 1, out.CancelledChanges)
	assert.Equal(t, 1, out.StoppedSchedules)
	assert.True(t, out.DomainReleased, "the seller has no other zone under the apex")

	// The zone: new account, the buyer's own domain, unverified, still active, no secrets, no offer.
	assert.Equal(t, s.to.String(), f.field(f.id, "accountId"))
	assert.Equal(t, model.ZoneStatusActive, f.field(f.id, "status"), "protection goes on")
	assert.NotEmpty(t, f.field(f.id, "transferredAt"), "events from before stay with the seller")
	assert.Equal(t, model.VerificationUnverified, f.field(f.id, "verificationStatus"))
	newDomain, err := uuid.Parse(f.field(f.id, "domainId"))
	require.NoError(t, err)
	assert.NotEqual(t, s.domain, newDomain)
	assert.Equal(t, zone.ClaimKey(s.to.String(), "example.com"), f.field(newDomain, "claimKey"))
	for _, field := range []string{
		"originKeyA", "originKeyAHint", "originKeySlot", "originLock",
		"transferCodeHash", "transferExpiresAt", "transferOfferedBy",
	} {
		assert.Empty(t, f.field(f.id, field), field)
	}
	// Its policy follows; the old account's scheduled scan stops; the draft is cancelled.
	for _, id := range []uuid.UUID{s.rule, s.ddos, s.list} {
		assert.Equal(t, s.to.String(), f.field(id, "accountId"))
	}
	assert.Empty(t, f.field(s.scheduled, "schedule"))
	assert.Equal(
		t,
		s.from.String(),
		f.field(s.scheduled, "accountId"),
		"scans stay with the seller",
	)
	assert.Equal(t, model.ChangeCancelled, f.field(s.draft, "status"))
	// The seller's proof of the apex is gone.
	assert.Equal(t, model.VerificationUnverified, f.field(s.domain, "verificationStatus"))
	assert.NotEqual(t, "old-token", f.field(s.domain, "verificationToken"))
	// One audit entry, and the code is used up.
	require.Len(t, f.sink.Entries, 1)
	_, err = f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	wantStatus(t, 404, err)
}

func TestABuyerWhoProvedTheApexKeepsTheZoneVerified(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	theirs := uuid.New()
	f.records.Store(model.Domains, theirs, map[string]any{
		"apexDomain":         "example.com",
		"accountId":          s.to.String(),
		"claimKey":           zone.ClaimKey(s.to.String(), "example.com"),
		"verificationStatus": model.VerificationVerified,
	})
	// The seller keeps another zone under the apex: its proof stays.
	f.records.Store(model.Zones, uuid.New(), map[string]any{
		"hostname": "blog.example.com",
		"status":   model.ZoneStatusActive,
		"domainId": s.domain.String(),
	})
	code := f.offer(t)
	f.quotaAllows()

	out, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	require.NoError(t, err)
	assert.True(t, out.Verified)
	assert.False(t, out.DomainReleased)
	assert.Equal(t, theirs.String(), f.field(f.id, "domainId"))
	assert.Equal(t, model.VerificationVerified, f.field(f.id, "verificationStatus"))
	assert.Equal(t, model.VerificationVerified, f.field(s.domain, "verificationStatus"))
}

func TestAcceptingIsRefusedWhenTheCodeOrTheAccountIsWrong(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	closed := uuid.New()
	f.records.Store(model.Accounts, closed, map[string]any{"status": model.AccountClosed})
	code := f.offer(t)
	accept := func(code, account string) error {
		_, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
			Code:      code,
			AccountID: account,
		})
		return err
	}

	wantStatus(t, 404, accept("zt_nope", s.to.String()))
	wantStatus(t, 404, accept(code[3:], s.to.String()))
	wantStatus(t, 422, accept(code, "not-an-id"))
	wantStatus(t, 409, accept(code, s.from.String()))
	wantStatus(t, 409, accept(code, closed.String()))
	wantStatus(t, 404, accept(code, uuid.NewString()))
	f.editors.creates = false
	wantStatus(t, 403, accept(code, s.to.String()))
	f.editors.err = errDown
	wantStatus(t, 500, accept(code, s.to.String()))
	f.editors.err, f.editors.creates = nil, true
	broken := *f.who
	broken.TenantID = "not-a-tenant"
	_, err := f.AcceptTransfer(t.Context(), &broken, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	assert.Error(t, err, "no unit of work without a tenant")
	assert.Equal(t, s.from.String(), f.field(f.id, "accountId"), "nothing moved")

	// An expired offer.
	f.editors.creates = true
	f.store(map[string]any{
		"hostname":          "shop.example.com",
		"status":            model.ZoneStatusActive,
		"accountId":         s.from.String(),
		"transferCodeHash":  f.field(f.id, "transferCodeHash"),
		"transferExpiresAt": time.Now().Add(-time.Minute).UTC().Format(standard.TimestampMillis),
	})
	wantStatus(t, 404, accept(code, s.to.String()))
}

func TestAZoneRemovedAfterTheOfferIsNotTaken(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	code := f.offer(t)
	hash := f.field(f.id, "transferCodeHash")
	expires := f.field(f.id, "transferExpiresAt")
	f.removed(time.Now())
	stored := f.records.Stored[f.id]
	stored.Data["transferCodeHash"] = json.RawMessage(`"` + hash + `"`)
	stored.Data["transferExpiresAt"] = json.RawMessage(`"` + expires + `"`)

	_, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	wantStatus(t, 409, err)
}

func TestRemovingAZoneEndsItsOffer(t *testing.T) {
	f := newFixture(t)
	f.transferScene()
	f.offer(t)
	_, err := f.Remove(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Empty(t, f.field(f.id, "transferCodeHash"))
}

// Every read or write a transfer makes can fail; each failure is returned, never swallowed.
func TestATransferStepThatFailsIsReported(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t)
		s := f.transferScene()
		code := f.offer(t)
		f.guards.EXPECT().WithinQuota(any1, any1, any1, any1).RunAndReturn(f.quotaWrite).Maybe()
		hit := f.records.FailNth(n)
		_, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
			Code:      code,
			AccountID: s.to.String(),
		})
		if reached = hit(); reached {
			assert.Error(t, err, "failure %d", n)
		}
	}
	for _, act := range []func(f *fixture) error{
		func(f *fixture) error { _, err := f.OfferTransfer(t.Context(), f.who, f.id); return err },
		func(f *fixture) error { _, err := f.CancelTransfer(t.Context(), f.who, f.id); return err },
	} {
		for n, reached := 1, true; reached; n++ {
			f := newFixture(t)
			f.transferScene()
			f.offer(t)
			hit := f.records.FailNth(n)
			err := act(f)
			if reached = hit(); reached {
				assert.Error(t, err, "failure %d", n)
			}
		}
	}
}

// A zone with more policy and scans than one page moves all of it.
func TestATransferMovesEveryPage(t *testing.T) {
	f := newFixture(t)
	s := f.transferScene()
	for range model.DefaultMaxListLimit + 5 {
		f.records.Store(model.FirewallRules, uuid.New(), map[string]any{
			"zoneId":    f.id.String(),
			"accountId": s.from.String(),
		})
		f.records.Store(model.ScanJobs, uuid.New(), map[string]any{
			"zoneId":   f.id.String(),
			"schedule": "@daily",
		})
	}
	// One rule is in the buyer's account already (written by a racing transfer): left alone.
	f.records.Store(model.FirewallRules, uuid.New(), map[string]any{
		"zoneId":    f.id.String(),
		"accountId": s.to.String(),
	})
	code := f.offer(t)
	f.quotaAllows()
	out, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
		Code:      code,
		AccountID: s.to.String(),
	})
	require.NoError(t, err)
	assert.Equal(t, 3+model.DefaultMaxListLimit+5, out.MovedPolicy)
	assert.Equal(t, 1+model.DefaultMaxListLimit+5, out.StoppedSchedules)
}

var errDown = errors.New("permissions are down")
