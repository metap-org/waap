package zoneaccount_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zoneaccount"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func obj(t *testing.T, kv map[string]any) action.Object {
	t.Helper()
	records := &actiontest.Records{}
	id := uuid.New()
	records.Store("x", id, kv)
	return records.Stored[id].Data
}

// A record of a zone takes the zone's account, whatever the client sends.
func TestARecordTakesItsZonesAccount(t *testing.T) {
	records := &actiontest.Records{}
	who := actiontest.Caller("admin")
	account, other := uuid.NewString(), uuid.NewString()
	zone, bare := uuid.New(), uuid.New()
	records.Store(model.Zones, zone, map[string]any{model.FieldAccountID: account})
	records.Store(model.Zones, bare, map[string]any{})
	jobs := zoneaccount.New(records, model.ScanJobs, model.Incidents)

	created, err := jobs.Create(t.Context(), model.ScanJobs, obj(t, map[string]any{
		model.FieldZoneID:    zone.String(),
		model.FieldAccountID: other,
	}), who, nil)
	require.NoError(t, err)
	assert.JSONEq(t, `"`+account+`"`, string(records.Stored[created.ID].Data[model.FieldAccountID]))

	for name, zoneID := range map[string]string{
		"zone with no account": bare.String(),
		"zone not readable":    uuid.NewString(),
		"no zone":              "",
	} {
		created, err := jobs.Create(t.Context(), model.ScanJobs, obj(t, map[string]any{
			model.FieldZoneID:    zoneID,
			model.FieldAccountID: other,
		}), who, nil)
		require.NoError(t, err, name)
		assert.NotContains(t, records.Stored[created.ID].Data, model.FieldAccountID, name)
	}

	// Moving the job restamps it; any other edit cannot set the account.
	_, err = jobs.Update(
		t.Context(),
		model.ScanJobs,
		created.ID,
		created.Version,
		obj(t, map[string]any{
			model.FieldZoneID: bare.String(),
		}),
		who,
		nil,
	)
	require.NoError(t, err)
	edit := records.Writes[len(records.Writes)-1].Data
	assert.NotContains(t, edit, model.FieldAccountID)

	job := records.Stored[created.ID]
	_, err = jobs.Update(t.Context(), model.ScanJobs, job.ID, job.Version, obj(t, map[string]any{
		model.FieldAccountID: other,
		model.FieldSchedule:  "0 3 * * *",
	}), who, nil)
	require.NoError(t, err)
	edit = records.Writes[len(records.Writes)-1].Data
	assert.NotContains(t, edit, model.FieldAccountID)
	assert.Contains(t, edit, model.FieldSchedule)
}

// Other entities pass through as they are.
func TestOtherEntitiesAreLeftAlone(t *testing.T) {
	records := &actiontest.Records{}
	who := actiontest.Caller("admin")
	b := zoneaccount.New(records, model.Incidents)
	account := uuid.NewString()
	created, err := b.Create(t.Context(), model.AlertNotifications, obj(t, map[string]any{
		model.FieldAccountID: account,
	}), who, nil)
	require.NoError(t, err)
	assert.Contains(t, records.Stored[created.ID].Data, model.FieldAccountID)
	_, err = b.Update(
		t.Context(),
		model.AlertNotifications,
		created.ID,
		created.Version,
		obj(t, map[string]any{
			model.FieldAccountID: account,
		}),
		who,
		nil,
	)
	require.NoError(t, err)
	assert.Contains(t, records.Writes[len(records.Writes)-1].Data, model.FieldAccountID)
}
