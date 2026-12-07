package changes

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// breakEveryStep runs act again and again, failing its n-th read or write, and lets check see what
// each failure left behind.
func breakEveryStep(
	t *testing.T,
	arrange func(*fixture) uuid.UUID,
	act func(*fixture, uuid.UUID) error,
	check func(*fixture, uuid.UUID, error),
) {
	t.Helper()
	for n, reached := 1, true; reached; n++ {
		f := newFixture()
		id := arrange(f)
		hit := f.records.FailNth(n)
		err := act(f, id)
		reached = hit()
		f.records.FailRead, f.records.FailWrite = nil, nil
		check(f, id, err)
		require.Less(t, n, 200)
	}
}

// A publish happens completely or not at all, whatever fails on the way.
func TestApprovalIsAllOrNothing(t *testing.T) {
	arrange := func(f *fixture) uuid.UUID { return f.pending(t) }
	for _, who := range []string{"approver", "author"} {
		breakEveryStep(t, arrange,
			func(f *fixture, id uuid.UUID) error {
				caller := f.approver
				if who == "author" {
					caller = f.author
				}
				_, err := f.Approve(t.Context(), caller, id, DecideInput{})
				return err
			},
			func(f *fixture, id uuid.UUID, err error) {
				if err != nil {
					assert.Equal(t, "old", f.field(f.rule, "name"))
					assert.Equal(t, model.ChangePendingReview, f.field(id, "status"))
					return
				}
				assert.Equal(t, "new", f.field(f.rule, "name"))
				assert.Equal(t, model.ChangePublished, f.field(id, "status"))
			})
	}
}

// Nothing that fails before a publish touches the zone's policy.
func TestAFailedStepLeavesThePolicyAlone(t *testing.T) {
	ctx := t.Context()
	pending := func(f *fixture) uuid.UUID { return f.pending(t) }
	nothing := func(*fixture) uuid.UUID { return uuid.Nil }
	mixed := func(f *fixture) []Operation {
		return append(f.rename(),
			Operation{
				Op:     OpUpdate,
				Entity: model.Zones,
				ID:     f.zone.String(),
				Data:   obj(map[string]any{"originAddress": "b"}),
			},
			Operation{
				Op:     OpCreate,
				Entity: model.IPAccessLists,
				Data:   obj(map[string]any{"value": "10.0.0.1"}),
			})
	}
	for name, tc := range map[string]struct {
		arrange func(*fixture) uuid.UUID
		act     func(*fixture, uuid.UUID) error
	}{
		"propose": {nothing, func(f *fixture, _ uuid.UUID) error { _, err := f.propose(t, mixed(f)); return err }},
		"delete": {nothing, func(f *fixture, _ uuid.UUID) error {
			_, err := f.propose(t, []Operation{{Op: OpDelete, Entity: model.FirewallRules, ID: f.rule.String()}})
			return err
		}},
		"revise": {pending, func(f *fixture, id uuid.UUID) error {
			_, err := f.Revise(ctx, f.author, id, ReviseInput{Operations: f.rename()})
			return err
		}},
		"submit": {pending, func(f *fixture, id uuid.UUID) error { _, err := f.Submit(ctx, f.author, id); return err }},
		"reject": {pending, func(f *fixture, id uuid.UUID) error {
			_, err := f.Reject(ctx, f.approver, id, DecideInput{Comment: "no"})
			return err
		}},
		"cancel": {pending, func(f *fixture, id uuid.UUID) error { _, err := f.Cancel(ctx, f.author, id); return err }},
	} {
		t.Run(name, func(t *testing.T) {
			breakEveryStep(t, tc.arrange, tc.act, func(f *fixture, _ uuid.UUID, _ error) {
				assert.Equal(t, "old", f.field(f.rule, "name"))
			})
		})
	}
}

// What is wrong with the caller, the permissions or the stored change stops every action.
func TestWhatStopsEveryAction(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt        func(*fixture, uuid.UUID)
		readsOnlyStore bool
	}{
		"no tenant":             {breakIt: func(f *fixture, _ uuid.UUID) { f.author.TenantID, f.approver.TenantID = "x", "x" }},
		"permissions down":      {breakIt: func(f *fixture, _ uuid.UUID) { f.policies.Err = actiontest.ErrDown }},
		"unreadable operations": {breakIt: func(f *fixture, id uuid.UUID) { f.records.Stored[id].Data[model.FieldOperations] = []byte("{") }, readsOnlyStore: true},
	} {
		f := newFixture()
		ctx, id := t.Context(), f.pending(t)
		tc.breakIt(f, id)
		_, err := f.Approve(ctx, f.author, id, DecideInput{})
		assert.Error(t, err, name)
		_, err = f.Reject(ctx, f.approver, id, DecideInput{Comment: "no"})
		if name != "permissions down" { // an admin needs no policy
			assert.Error(t, err, name)
		}
		_, err = f.Submit(ctx, f.author, id)
		assert.Error(t, err, name)
		_, err = f.Revise(ctx, f.author, id, ReviseInput{Operations: f.rename()})
		assert.Error(t, err, name)
		if !tc.readsOnlyStore {
			_, err = f.propose(t, f.rename())
			assert.Error(t, err, name)
		}
		if name != "permissions down" { // cancelling is the author's right, not a policy's
			_, err = f.Cancel(ctx, f.author, id)
			assert.Error(t, err, name)
		}
	}
}

// A stored value that is not JSON cannot be compared, so nothing is published over it.
func TestUnreadableRecordsStopACheck(t *testing.T) {
	for _, field := range []string{"name", "originAddress"} {
		f := newFixture()
		id := f.rule
		if field == "originAddress" {
			id = f.zone
		}
		f.records.Stored[id].Data[field] = []byte("{")
		_, err := f.propose(
			t,
			[]Operation{
				{
					Op:     OpUpdate,
					Entity: model.Zones,
					ID:     f.zone.String(),
					Data:   obj(map[string]any{"originPort": 1}),
				},
			},
		)
		assert.Error(t, err, field)
	}
}

func TestWhatChangedSinceTheDraft(t *testing.T) {
	f := newFixture()
	ctx, id := t.Context(), f.pending(t)

	f.records.Stored[f.rule].Data["priority"] = []byte("{") // cannot be compared any more
	_, err := f.Approve(ctx, f.approver, id, DecideInput{})
	assert.Error(t, err)

	f.policies = &permissiontest.Store{} // the author's rights were taken away
	f.Permissions = permission.NewPermissionService(f.policies)
	_, err = f.Submit(ctx, f.author, id)
	assert.Equal(t, 403, actiontest.Status(err))
}
