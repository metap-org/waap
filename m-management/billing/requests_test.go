package billing

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

func TestAnAccountAdminAsksForAPlan(t *testing.T) {
	f := newFixture()
	f.asked(t, f.big)
	written := f.records.Written(model.PlanChanges)
	assert.Equal(t, "pending", written["status"])
	assert.Equal(t, "Acme", written["customerName"])

	_, err := f.ask(t, f.mid)
	assert.Equal(t, 409, actiontest.Status(err), "one request at a time")

	mine, err := f.MyPlanRequests(t.Context(), f.member, "")
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, "big", mine[0]["planName"])
}

func TestRefusedRequests(t *testing.T) {
	f := newFixture()
	ctx, off := t.Context(), uuid.New()
	f.records.Store(model.Plans, off, map[string]any{"name": "old"})
	stranger := actiontest.Caller()

	_, err := f.RequestPlanChange(ctx, stranger, f.account.String(), f.big.String(), "")
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.MyPlanRequests(ctx, stranger, f.account.String())
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.RequestPlanChange(ctx, f.member, "x", f.big.String(), "")
	assert.Equal(t, 422, actiontest.Status(err))
	_, err = f.MyPlanRequests(ctx, f.member, "x")
	assert.Equal(t, 422, actiontest.Status(err))
	_, err = f.RequestPlanChange(ctx, f.member, "", "x", "")
	assert.Equal(t, 422, actiontest.Status(err))
	for name, plan := range map[string]uuid.UUID{"no such plan": uuid.New(), "not offered": off, "already on it": f.small} {
		_, err = f.ask(t, plan)
		assert.Equal(t, 422, actiontest.Status(err), name)
	}
	assert.Empty(t, f.records.Log())
}

// Two requests at once both pass the check; the unique key lets only one in.
func TestTheUniqueKeyAllowsOneOpenRequest(t *testing.T) {
	f := newFixture()
	f.records.WriteErr = action.NewError(409, errcode.UniqueViolation, "")
	_, err := f.ask(t, f.big)
	assert.ErrorContains(t, err, "already a request waiting")
}

// The caller who names no account and administers none gets the default account.
func TestTheDefaultAccount(t *testing.T) {
	f := newFixture()
	_, err := f.MyPlanRequests(t.Context(), f.operator, "")
	assert.Equal(t, 422, actiontest.Status(err), "there is none yet")
	f.records.Store(model.Accounts, uuid.New(), map[string]any{"slug": model.DefaultAccountSlug})
	_, err = f.MyPlanRequests(t.Context(), f.operator, "")
	assert.NoError(t, err)
	f.records.FailReads("list", model.Accounts)
	_, err = f.MyPlanRequests(t.Context(), f.operator, "")
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestOnlyTheOperatorDecidesOnce(t *testing.T) {
	f := newFixture()
	id := f.asked(t, f.big)
	_, err := f.DecidePlanChange(t.Context(), f.member, id, true, "", now)
	assert.Equal(t, 403, actiontest.Status(err))
	got, err := f.decide(t, id, false)
	require.NoError(t, err)
	assert.Equal(t, "rejected", got["status"])
	_, err = f.decide(t, id, true)
	assert.Equal(t, 409, actiontest.Status(err))
}

// An upgrade applies now; a downgrade waits for the end of the billing period.
func TestApprovalAppliesUpgradesNowAndDowngradesLater(t *testing.T) {
	for _, tc := range []struct {
		name       string
		subscribed bool
		target     string
		applied    string
		field      string
	}{
		{"upgrade", true, "big", "now", "planId"},
		{"first subscription, upgrade", false, "big", "now", "planId"},
		{"downgrade", true, "small", "scheduled", "pendingPlanId"},
		{"first subscription, downgrade", false, "free", "scheduled", "pendingPlanId"},
	} {
		f := newFixture()
		target := map[string]uuid.UUID{"big": f.big, "small": f.small}[tc.target]
		if tc.target == "free" { // below the default plan
			target = uuid.New()
			f.plan(target, "free", 1, 1)
		}
		if tc.subscribed {
			f.subscribe(f.mid)
		}
		got, err := f.decide(t, f.asked(t, target), true)
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.applied, got["applied"], tc.name)
		assert.Equal(t, target.String(), f.records.Written(model.Subscriptions)[tc.field], tc.name)
	}
}

// What cannot be applied is handed back, so it can be decided again.
func TestAFailedApprovalReopensTheRequest(t *testing.T) {
	for _, subscribed := range []bool{true, false} {
		for n, reached := 1, true; reached; n++ {
			f := newFixture()
			if subscribed {
				f.subscribe(f.mid)
			}
			id := f.asked(t, f.big)
			hit := f.records.FailNth(n)
			_, err := f.decide(t, id, true)
			reached = hit()
			if err != nil {
				assert.Equal(
					t,
					`"pending"`,
					string(f.records.Stored[id].Data[model.FieldStatus]),
					"call %d",
					n,
				)
			}
		}
	}
}

func TestAskingAndListingFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture()
		hit := f.records.FailNth(n)
		_, _ = f.ask(t, f.big)
		reached = hit()
	}
	for n, reached := 1, true; reached; n++ {
		f := newFixture()
		f.asked(t, f.big)
		hit := f.records.FailNth(n)
		_, _ = f.MyPlanRequests(t.Context(), f.member, "")
		reached = hit()
	}
}

// A request that names no account or plan, or a plan since removed, is not applied.
func TestARequestThatCannotBeApplied(t *testing.T) {
	for name, data := range map[string]map[string]any{
		"no account":   {"status": "pending"},
		"no plan":      {"status": "pending", "accountId": uuid.NewString()},
		"plan is gone": {"status": "pending", "accountId": uuid.NewString(), "requestedPlanId": uuid.NewString()},
	} {
		f, id := newFixture(), uuid.New()
		f.records.Store(model.PlanChanges, id, data)
		_, err := f.decide(t, id, true)
		assert.Error(t, err, name)
	}
}

// Even a reopen that fails reports what went wrong first.
func TestARequestThatCannotBeReopened(t *testing.T) {
	f, id := newFixture(), uuid.New()
	f.records.Store(model.PlanChanges, id, map[string]any{"status": "pending"})
	writes := 0
	f.records.FailWrite = func(actiontest.Write) error {
		if writes++; writes > 1 {
			return actiontest.ErrDown
		}
		return nil
	}
	_, err := f.decide(t, id, true)
	assert.Error(t, err)
}
