package changes

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShape(t *testing.T) {
	id, data := uuid.NewString(), obj(map[string]any{"name": "n"})
	rule := func(op, id string, data action.Object) Operation {
		return Operation{
			Op:     op,
			Entity: model.FirewallRules,
			ID:     id,
			Data:   data,
		}
	}
	for name, ops := range map[string][]Operation{
		"nothing":              {},
		"too many":             make([]Operation, MaxOperations+1),
		"not policy":           {{Op: OpCreate, Entity: model.Domains, Data: data}},
		"create with an id":    {rule(OpCreate, id, data)},
		"update without data":  {rule(OpUpdate, id, nil)},
		"delete with data":     {rule(OpDelete, id, data)},
		"unknown op":           {rule("move", id, data)},
		"no id":                {rule(OpDelete, "", nil)},
		"twice":                {rule(OpDelete, id, nil), rule(OpDelete, id, nil)},
		"create a zone":        {{Op: OpCreate, Entity: model.Zones, Data: data}},
		"another zone setting": {{Op: OpUpdate, Entity: model.Zones, ID: id, Data: data}},
	} {
		assert.Equal(t, 422, actiontest.Status(validateShape(ops)), name)
	}
	f := newFixture()
	_, err := f.propose(t, nil)
	assert.Equal(t, 422, actiontest.Status(err))
	_, err = f.Revise(t.Context(), f.author, id1, ReviseInput{})
	assert.Equal(t, 422, actiontest.Status(err))
	_, err = f.Propose(t.Context(), f.author, f.zone, ProposeInput{
		Title:      " ",
		Operations: f.rename(),
	})
	assert.Equal(t, 422, actiontest.Status(err))
	_, err = f.Reject(t.Context(), f.author, id1, DecideInput{})
	assert.Equal(t, 422, actiontest.Status(err))
}

var id1 = uuid.New()

// A mistake in the change is kept on the draft, which then cannot be submitted.
func TestAMistakeIsReportedOnTheDraft(t *testing.T) {
	f := newFixture()
	other := uuid.NewString()
	for name, ops := range map[string][]Operation{
		"a record of no zone":  {{Op: OpDelete, Entity: model.FirewallRules, ID: other}},
		"another zone's data":  {{Op: OpCreate, Entity: model.FirewallRules, Data: obj(map[string]any{"zoneId": other})}},
		"another zone's setup": {{Op: OpUpdate, Entity: model.Zones, ID: other, Data: obj(map[string]any{"originAddress": "b"})}},
	} {
		out, err := f.propose(t, ops)
		require.NoError(t, err, name)
		assert.False(t, out.Check.OK, name)
		require.NotNil(t, out.Check.Error, name)

		_, err = f.Submit(t.Context(), f.author, uuid.MustParse(out.ID))
		assert.Equal(t, 409, actiontest.Status(err), name)
	}
}

func TestAChangeThatChangesNothing(t *testing.T) {
	f := newFixture()
	ops := f.rename()
	ops[0].Data = obj(map[string]any{"name": "old"})
	out, err := f.propose(t, ops)
	require.NoError(t, err)
	assert.False(t, out.Check.OK)
	assert.Equal(t, "no_change", out.Check.Error.Code)
}

func TestZoneSettingsAndDeletesShowInTheDiff(t *testing.T) {
	f := newFixture()
	out, err := f.propose(t, []Operation{
		{
			Op:     OpUpdate,
			Entity: model.Zones,
			ID:     f.zone.String(),
			Data:   obj(map[string]any{"originAddress": "b"}),
		},
		{Op: OpDelete, Entity: model.FirewallRules, ID: f.rule.String()},
		{Op: OpCreate, Entity: model.IPAccessLists, Data: obj(map[string]any{"value": "10.0.0.1"})},
	})
	require.NoError(t, err)
	var kinds []string
	for _, d := range out.Diff {
		kinds = append(kinds, d.Kind+" "+d.Entity)
	}
	assert.Equal(
		t,
		[]string{"update waf.zones", "delete waf.firewall_rules", "create waf.ip_access_lists"},
		kinds,
	)

	// Publishing a change to the settings alone records no new policy version.
	id := f.draft(
		t,
		[]Operation{
			{
				Op:     OpUpdate,
				Entity: model.Zones,
				ID:     f.zone.String(),
				Data:   obj(map[string]any{"originAddress": "c"}),
			},
		},
	)
	_, err = f.Submit(t.Context(), f.author, id)
	require.NoError(t, err)
	published, err := f.Approve(t.Context(), f.approver, id, DecideInput{})
	require.NoError(t, err)
	assert.Zero(t, published.PublishedVersion)
}

// A refusal of the caller, or a failure of the service, is not a mistake in the change.
func TestWhatStopsACheck(t *testing.T) {
	refused := action.NewError(403, "forbidden", "")
	for _, want := range []error{refused, actiontest.ErrDown} {
		f := newFixture()
		f.records.FailWrite = func(w actiontest.Write) error {
			if w.Entity == model.FirewallRules {
				return want
			}
			return nil
		}
		_, err := f.propose(t, f.rename())
		assert.True(t, errors.Is(err, want), "%v", err)
	}
}

// swallows commits whatever the work says, as a unit without a transaction would.
type swallows struct{ *actiontest.Sink }

func (s swallows) Atomic(
	ctx context.Context,
	_ uuid.UUID,
	work func(context.Context, action.Writer) error,
) error {
	_ = s.Sink.Atomic(ctx, uuid.Nil, work)
	return nil
}

// Without a transaction the check would have kept what it wrote.
func TestACheckNeedsATransaction(t *testing.T) {
	f := newFixture()
	f.Sink = swallows{f.sink}
	_, err := f.propose(t, f.rename())
	assert.ErrorContains(t, err, "needs a transaction")
}
