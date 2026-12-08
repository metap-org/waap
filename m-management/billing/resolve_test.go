package billing

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An account gets its subscription's plan, else the default plan, else the fallback.
func TestResolveFollowsSubscriptionThenDefaultThenFallback(t *testing.T) {
	f := newFixture()
	resolved := func(account uuid.UUID) model.PlanResolution {
		res, err := f.Resolve(t.Context(), account)
		require.NoError(t, err)
		return res
	}
	assert.Equal(t, "small", resolved(f.account).Plan.Name, "the default")
	assert.Equal(t, "small", resolved(uuid.Nil).Plan.Name, "an account not created yet")
	f.subscribe(f.mid)
	res := resolved(f.account)
	assert.True(t, res.Enforced)
	assert.Equal(t, "mid", res.Plan.Name)
	assert.Len(t, res.Plans, 3)

	delete(f.records.Stored, f.mid)
	assert.Equal(t, "small", resolved(f.account).Plan.Name, "a plan that is gone")
	delete(f.records.Stored, f.small)
	assert.Equal(t, FallbackPlan, resolved(f.account).Plan)
}

func TestNothingIsResolvedWhenPlansAreOff(t *testing.T) {
	f := newFixture()
	f.Enforce = false
	res, err := f.Resolve(t.Context(), f.account)
	require.NoError(t, err)
	assert.False(t, res.Enforced)
	_, enforced, err := f.For(t.Context(), f.account)
	require.NoError(t, err)
	assert.False(t, enforced)

	_, err = f.ask(t, f.big)
	assert.Equal(t, 403, actiontest.Status(err))
	mine, err := f.MyPlanRequests(t.Context(), f.member, "")
	require.NoError(t, err)
	assert.Empty(t, mine)
	_, err = f.decide(t, uuid.New(), true)
	assert.Equal(t, 403, actiontest.Status(err))
}

func TestResolveFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture()
		f.subscribe(f.mid)
		hit := f.records.FailNth(n)
		res, err := f.Resolve(t.Context(), f.account)
		reached = hit()
		if err == nil {
			assert.True(t, res.Enforced)
		}
	}
	f := newFixture()
	f.records.FailReads("list", model.Plans)
	_, err := f.Enabled(t.Context())
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("PLANS_ENFORCED", "true")
	assert.True(t, LoadConfig().Enforce)
}
