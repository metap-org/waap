package changes

import (
	"testing"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestADraftChangesNothing(t *testing.T) {
	f := newFixture()
	out, err := f.propose(t, f.rename())
	require.NoError(t, err)
	assert.True(t, out.Check.OK)
	require.Len(t, out.Diff, 1)
	assert.Equal(t, OpUpdate, out.Diff[0].Kind)
	assert.Equal(t, "old", f.field(f.rule, "name"))
	assert.Equal(t, []string{"create waf.change_requests"}, f.records.Log())
}

func TestApprovingPublishesTheChange(t *testing.T) {
	f := newFixture()
	id := f.pending(t)
	out, err := f.Approve(t.Context(), f.approver, id, DecideInput{Comment: "fine"})
	require.NoError(t, err)
	assert.Equal(t, model.ChangePublished, out.Status)
	assert.Equal(t, "new", f.field(f.rule, "name"))
	assert.Equal(t, model.DecisionApproved, f.field(id, model.FieldDecision))
	assert.Equal(t, []string{"policy-change:" + f.zone.String()}, f.locks.Keys)

	_, err = f.Approve(t.Context(), f.approver, id, DecideInput{})
	assert.Equal(t, 409, actiontest.Status(err), "already published")
}

func TestApprovingYourOwnChange(t *testing.T) {
	f := newFixture()
	id := f.pending(t)
	f.mode(model.ChangeControlFourEyes)
	_, err := f.Approve(t.Context(), f.author, id, DecideInput{})
	assert.Equal(t, 403, actiontest.Status(err))

	f.mode(model.ChangeControlReview)
	_, err = f.Approve(t.Context(), f.author, id, DecideInput{})
	require.NoError(t, err)
	assert.Equal(t, model.DecisionSelfConfirmed, f.field(id, model.FieldDecision))
}

// The diff was made against one policy; another one needs a new look.
func TestAStaleChangeIsNotPublished(t *testing.T) {
	f := newFixture()
	id := f.pending(t)
	f.records.Store(model.FirewallRules, f.rule, f.validRule("edited"))
	_, err := f.Approve(t.Context(), f.approver, id, DecideInput{})
	assert.Equal(t, 409, actiontest.Status(err))
	assert.Equal(t, "edited", f.field(f.rule, "name"))

	_, err = f.Submit(t.Context(), f.author, id) // submitted again, it takes a new diff
	require.NoError(t, err)
	_, err = f.Approve(t.Context(), f.approver, id, DecideInput{})
	assert.NoError(t, err)
}

func TestRejectThenReviseThenCancel(t *testing.T) {
	f := newFixture()
	id := f.pending(t)
	got, err := f.Reject(t.Context(), f.approver, id, DecideInput{Comment: "no"})
	require.NoError(t, err)
	assert.Equal(t, model.ChangeRejected, got.Status)

	out, err := f.Revise(t.Context(), f.author, id, ReviseInput{Operations: f.rename()})
	require.NoError(t, err)
	assert.Equal(t, model.ChangeDraft, out.Status)

	got, err = f.Cancel(t.Context(), f.author, id)
	require.NoError(t, err)
	assert.Equal(t, model.ChangeCancelled, got.Status)
	_, err = f.Cancel(t.Context(), f.author, id)
	assert.Equal(t, 409, actiontest.Status(err))
	_, err = f.Submit(t.Context(), f.author, id)
	assert.Equal(t, 409, actiontest.Status(err))
	_, err = f.Revise(t.Context(), f.author, id, ReviseInput{Operations: f.rename()})
	assert.Equal(t, 409, actiontest.Status(err))
	_, err = f.Reject(t.Context(), f.approver, id, DecideInput{Comment: "no"})
	assert.Equal(t, 409, actiontest.Status(err))
}

func TestWhoMayDoWhat(t *testing.T) {
	f := newFixture()
	ctx, id := t.Context(), f.pending(t)
	other := actiontest.Caller("analyst")
	other.TenantID = f.author.TenantID

	for name, call := range map[string]func() error{
		"revise another's": func() error { _, err := f.Revise(ctx, other, id, ReviseInput{Operations: f.rename()}); return err },
		"submit another's": func() error { _, err := f.Submit(ctx, other, id); return err },
		"cancel another's": func() error { _, err := f.Cancel(ctx, other, id); return err },
		"reject your own":  func() error { _, err := f.Reject(ctx, f.author, id, DecideInput{Comment: "x"}); return err },
	} {
		assert.Equal(t, 403, actiontest.Status(call()), name)
	}

	viewer := actiontest.Caller("viewer")
	viewer.TenantID = f.author.TenantID
	_, err := f.Approve(ctx, viewer, id, DecideInput{})
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.Reject(ctx, viewer, id, DecideInput{Comment: "x"})
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.Propose(ctx, viewer, f.zone, ProposeInput{
		Title:      "t",
		Operations: f.rename(),
	})
	assert.Equal(t, 403, actiontest.Status(err))

	_, err = f.Cancel(ctx, f.approver, id) // an admin may cancel anyone's
	assert.NoError(t, err)
}

// A global change reaches every zone: only an admin decides it, and it records no version.
func TestGlobalChanges(t *testing.T) {
	f := newFixture()
	ctx := t.Context()
	ops := []Operation{
		{
			Op:     OpCreate,
			Entity: model.IPAccessLists,
			Data:   obj(map[string]any{"value": "10.0.0.1", "zoneId": nil}),
		},
	}
	out, err := f.ProposeGlobal(ctx, f.author, ProposeInput{
		Title:      "t",
		Operations: ops,
	})
	require.NoError(t, err)
	require.True(t, out.Check.OK, "%+v", out.Check)
	id := f.records.Writes[0].ID
	_, err = f.Submit(ctx, f.author, id)
	require.NoError(t, err)

	_, err = f.Approve(ctx, f.author, id, DecideInput{})
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.Approve(ctx, f.approver, id, DecideInput{})
	require.NoError(t, err)
}

// The emergency switch is not a traffic setting a change owns: it leaves a waiting change approvable.
func TestTheEmergencySwitchDoesNotMakeAZoneChangeStale(t *testing.T) {
	f := newFixture()
	id := f.draft(
		t,
		[]Operation{
			{
				Op:     OpUpdate,
				Entity: model.Zones,
				ID:     f.zone.String(),
				Data:   obj(map[string]any{"originAddress": "b"}),
			},
		},
	)
	_, err := f.Submit(t.Context(), f.author, id)
	require.NoError(t, err)
	f.records.Stored[f.zone].Data["underAttackUntil"] = []byte(`"2030-01-01T00:00:00Z"`)
	_, err = f.Approve(t.Context(), f.approver, id, DecideInput{})
	assert.NoError(t, err)
}

func TestNoChangeIsProposedForARemovedZone(t *testing.T) {
	f := newFixture()
	f.records.Store(model.Zones, f.zone, map[string]any{
		"accountId": f.account.String(),
		"status":    model.ZoneStatusRemoved,
	})
	_, err := f.propose(t, f.rename())
	assert.Equal(t, 409, actiontest.Status(err))
	assert.Empty(t, f.records.Log())
}
