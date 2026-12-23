package domain_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A domain is made with its account's first zone under it (ADR-0057), never by a client.
func TestAClientDoesNotCreateADomain(t *testing.T) {
	f := newFixture(t)
	for _, data := range []action.Object{
		{model.FieldApexDomain: []byte(`"example.org"`)},
		{model.FieldVerificationStatus: []byte(`"verified"`)},
	} {
		_, err := f.Backend().Create(t.Context(), model.Domains, data, f.who, nil)
		assert.Equal(t, 400, actiontest.Status(err))
	}
	assert.Empty(t, f.records.Log())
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
