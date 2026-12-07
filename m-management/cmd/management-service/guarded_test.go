package main

import (
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The record routes write through whatever WrapBackend returns, so it must be the guarded one: a
// client may not claim a zone or a domain is verified, nor write a change request.
func TestRecordWritesOverRESTAreGuarded(t *testing.T) {
	app := webtest.New(t)
	backend, err := options().WrapBackend(app.State)
	require.NoError(t, err)

	claim := action.Object{model.FieldVerificationStatus: []byte(`"verified"`)}
	for entity, data := range map[string]action.Object{model.Zones: claim, model.Domains: claim, model.ChangeRequests: {}} {
		_, err := backend.Create(t.Context(), entity, data, app.Caller("admin"), nil)
		assert.GreaterOrEqual(t, actiontest.Status(err), 400, entity)
		assert.Less(t, actiontest.Status(err), 500, entity)
	}
	assert.Empty(t, app.Records.Log())
}
