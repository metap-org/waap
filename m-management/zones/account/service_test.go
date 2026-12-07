package account_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/accountmock"
	"github.com/metap-org/waap/m-management/zones/account"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const any1 = mock.Anything

var fourEyes = action.Object{model.FieldChangeControl: []byte(`"fourEyes"`)}

type fixture struct {
	action.Backend
	records   *actiontest.Records
	approvers *accountmock.Approvers
	who       *permission.RequestContext
	id        uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{
		records:   &actiontest.Records{},
		approvers: accountmock.NewApprovers(t),
		who:       actiontest.Caller("admin"),
		id:        uuid.New(),
	}
	f.records.Store(model.Accounts, f.id, map[string]any{"changeControl": "off"})
	f.Backend = account.NewService(f.records, f.approvers).Backend() // as REST reaches it
	return f
}

func (f *fixture) update(t *testing.T, data action.Object) int {
	_, err := f.Update(t.Context(), model.Accounts, f.id, 1, data, f.who, nil)
	return actiontest.Status(err)
}

func (f *fixture) create(t *testing.T, data action.Object) int {
	_, err := f.Create(t.Context(), model.Accounts, data, f.who, nil)
	return actiontest.Status(err)
}

// Two-person approval needs two people to exist.
func TestFourEyesNeedsTwoApprovers(t *testing.T) {
	for count, want := range map[int]int{1: 422, 2: 200} {
		f := newFixture(t)
		f.approvers.EXPECT().CountApprovers(any1, uuid.Nil, f.who).Return(count, nil)
		f.approvers.EXPECT().CountApprovers(any1, f.id, f.who).Return(count, nil)
		assert.Equal(t, want, f.create(t, fourEyes), count)
		assert.Equal(t, want, f.update(t, fourEyes), count)
	}
}

func TestApproversAreNotCountedWhenNothingTurnsFourEyesOn(t *testing.T) {
	f := newFixture(t) // the mock expects no call
	assert.Equal(t, 200, f.update(t, nil))
	f.records.Store(model.Accounts, f.id, map[string]any{"changeControl": "fourEyes"})
	assert.Equal(t, 200, f.update(t, fourEyes)) // already on
	assert.Equal(t, 200, f.create(t, nil))

	_, err := account.NewService(f.records, nil).Create(t.Context(), f.who, fourEyes, nil)
	require.NoError(t, err)
}

func TestFourEyesFailures(t *testing.T) {
	f := newFixture(t)
	f.records.FailReads("get", model.Accounts)
	assert.Equal(t, 500, f.update(t, fourEyes))

	f = newFixture(t)
	f.approvers.EXPECT().CountApprovers(any1, any1, any1).Return(0, actiontest.ErrDown)
	assert.Equal(t, 500, f.create(t, fourEyes))
	assert.Equal(t, 500, f.update(t, fourEyes))
	assert.Empty(t, f.records.Log())
}

func (f *fixture) close(t *testing.T) error {
	_, err := f.Transition(
		t.Context(),
		model.Accounts,
		f.id,
		action.Move{
			Action:          model.AccountClose,
			ExpectedVersion: 1,
		},
		nil,
		f.who,
		nil,
	)
	return err
}

func TestAnAccountWithRunningZonesCannotClose(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		f.records.Store(
			model.Zones,
			uuid.New(),
			map[string]any{
				"accountId": f.id.String(),
				"status":    "active",
				"hostname":  name + ".test",
			},
		)
	}
	err := f.close(t)
	assert.Equal(t, 409, actiontest.Status(err))
	assert.ErrorContains(t, err, "a.test, b.test, c.test, d.test, e.test and 1 more")

	f.records.FailReads("list", model.Zones)
	assert.Equal(t, 500, actiontest.Status(f.close(t)))
	assert.Empty(t, f.records.Log())
}

func TestAnIdleAccountCloses(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.close(t))
	assert.Equal(t, []string{"transition waf.accounts"}, f.records.Log())
}

// A record service that gives no total still counts what it returned.
func TestClosingCountsWithoutATotal(t *testing.T) {
	f := newFixture(t)
	f.records.Listed = map[string][]action.Record{model.Zones: {{ID: uuid.New()}}}
	assert.ErrorContains(t, f.close(t), "and 2 more")
}
