package changes

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) applyNow(t *testing.T, ops []Operation) (Outcome, error) {
	return f.ApplyNow(t.Context(), f.author, f.zone, ProposeInput{
		Title:      "Rollback to config version 3",
		Operations: ops,
	})
}

// Without change control a change applies at once, as one step, and leaves no change request.
func TestAChangeAppliedAtOnce(t *testing.T) {
	f := newFixture()
	f.mode(model.ChangeControlOff)
	out, err := f.applyNow(t, f.rename())
	require.NoError(t, err)
	assert.Equal(t, model.ChangePublished, out.Status)
	assert.True(t, out.Check.OK)
	require.Len(t, out.Diff, 1)
	assert.Equal(t, "new", f.field(f.rule, "name"))
	for _, w := range f.records.Log() {
		assert.NotContains(t, w, model.ChangeRequests)
	}
}

func TestWhatIsNotAppliedAtOnce(t *testing.T) {
	f := newFixture() // under review
	_, err := f.applyNow(t, f.rename())
	assert.Equal(t, 409, actiontest.Status(err), "change control asks for a change request")
	assert.Equal(t, "old", f.field(f.rule, "name"))

	f.mode(model.ChangeControlOff)
	_, err = f.ApplyNow(t.Context(), f.author, f.zone, ProposeInput{Operations: f.rename()})
	assert.Equal(t, 422, actiontest.Status(err), "no title")
	_, err = f.applyNow(t, nil)
	assert.Equal(t, 422, actiontest.Status(err), "no operation")

	_, err = f.ApplyNow(t.Context(), f.author, uuid.New(), ProposeInput{
		Title:      "x",
		Operations: f.rename(),
	})
	assert.Error(t, err, "no such zone")

	_, err = f.ApplyNow(t.Context(), actiontest.Caller("viewer"), f.zone, ProposeInput{
		Title:      "x",
		Operations: f.rename(),
	})
	assert.Equal(t, 403, actiontest.Status(err), "may not write rules")

	_, err = f.applyNow(t, []Operation{{
		Op:     OpUpdate,
		Entity: model.FirewallRules,
		ID:     uuid.NewString(),
		Data:   obj(map[string]any{"name": "x"}),
	}})
	assert.Equal(t, 404, actiontest.Status(err), "a record the zone does not have")
	assert.Equal(t, "old", f.field(f.rule, "name"))

	who := *f.author
	who.TenantID = "x"
	_, err = f.ApplyNow(t.Context(), &who, f.zone, ProposeInput{Title: "x", Operations: f.rename()})
	assert.Error(t, err, "no unit for the caller")

	f.records.FailReads("get", model.Accounts)
	_, err = f.applyNow(t, f.rename())
	assert.Error(t, err, "change control cannot be read")
}

// Any failure along the way is an error, whichever read or write it is.
func TestEveryFailureOfAChangeAppliedAtOnce(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture()
		f.mode(model.ChangeControlOff)
		hit := f.records.FailNth(n)
		_, err := f.applyNow(t, f.rename())
		if reached = hit(); reached {
			assert.Error(t, err, "failure %d", n)
		}
	}
}
