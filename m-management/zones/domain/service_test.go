package domain_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestANewDomainStartsUnprovedWithTheServersToken(t *testing.T) {
	f := newFixture(t)
	_, err := f.Backend().
		Create(t.Context(), model.Domains, action.Object{model.FieldVerificationToken: []byte(`"mine"`)}, f.who, nil)
	require.NoError(t, err)
	written := f.records.Written(model.Domains)
	assert.Equal(t, "unverified", written["verificationStatus"])
	assert.NotEqual(t, "mine", written["verificationToken"])

	_, err = f.Backend().
		Create(t.Context(), model.Domains, action.Object{model.FieldVerificationStatus: []byte(`"verified"`)}, f.who, nil)
	assert.Equal(t, 422, actiontest.Status(err))
}

func TestChangesAreCheckedBeforeTheyAreWritten(t *testing.T) {
	f := newFixture(t)
	backend, ctx := f.Backend(), t.Context()
	f.guards.EXPECT().
		CheckChange(any1, f.id, any1, f.who).
		Return(action.Conflict("refused", "")).
		Twice()
	_, err := backend.Update(ctx, model.Domains, f.id, 1, nil, f.who, nil)
	assert.Equal(t, 409, actiontest.Status(err))
	_, err = backend.Transition(ctx, model.Domains, f.id, action.Move{
		Action:          "retire",
		ExpectedVersion: 1,
	}, nil, f.who, nil)
	assert.Equal(t, 409, actiontest.Status(err))
	assert.Empty(t, f.records.Log())

	f.guards.EXPECT().CheckChange(any1, f.id, any1, f.who).Return(nil)
	_, err = backend.Update(ctx, model.Domains, f.id, 1, nil, f.who, nil)
	require.NoError(t, err)
	_, err = backend.Transition(ctx, model.Domains, f.id, action.Move{
		Action:          "retire",
		ExpectedVersion: 2,
	}, nil, f.who, nil)
	require.NoError(t, err)
}
