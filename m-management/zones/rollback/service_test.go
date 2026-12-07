package rollback_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/rollback"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rollbackFixture is a zone under the given change control with one version kept of it.
func rollbackFixture(t *testing.T, mode string) (rollback.Service, *actiontest.Records, uuid.UUID) {
	records, account, zone := &actiontest.Records{}, uuid.New(), uuid.New()
	records.Store(model.Accounts, account, map[string]any{"changeControl": mode})
	records.Store(model.Zones, zone, map[string]any{"accountId": account.String()})
	version := uuid.New()
	records.Store(model.PolicyVersions, version, map[string]any{
		"zoneId": zone.String(), model.FieldVersion: 1, "snapshot": versions.Snapshot{},
	})
	return rollback.Service{
		Records: records,
		Sink:    &actiontest.Sink{},
	}, records, version
}

func TestRollback(t *testing.T) {
	s, _, version := rollbackFixture(t, model.ChangeControlOff)
	got, err := s.Rollback(t.Context(), actiontest.Caller("admin"), version)
	require.NoError(t, err)
	assert.EqualValues(t, 1, got.RestoredVersion)
}

// Under change control only a version that was approved may be restored without approval.
func TestRollbackUnderChangeControl(t *testing.T) {
	s, records, version := rollbackFixture(t, model.ChangeControlReview)
	who := actiontest.Caller("admin")
	_, err := s.Rollback(t.Context(), who, version)
	assert.Equal(t, 409, actiontest.Status(err))

	records.Stored[version].Data["contentHash"] = []byte(`"h"`)
	records.Stored[version].Data["changeRequestId"] = []byte(`"req"`)
	_, err = s.Rollback(t.Context(), who, version)
	assert.NoError(t, err)
}

func TestRollbackFailures(t *testing.T) {
	for name, breakIt := range map[string]func(*actiontest.Records){
		"version unreadable": func(r *actiontest.Records) { r.FailReads("get", model.PolicyVersions) },
		"mode unreadable":    func(r *actiontest.Records) { r.FailReads("get", model.Zones) },
		"restore fails":      func(r *actiontest.Records) { r.FailWrites(model.PolicyVersions) },
	} {
		s, records, version := rollbackFixture(t, model.ChangeControlOff)
		breakIt(records)
		_, err := s.Rollback(t.Context(), actiontest.Caller("admin"), version)
		assert.ErrorIs(t, err, actiontest.ErrDown, name)
	}
	s, _, version := rollbackFixture(t, model.ChangeControlOff)
	who := actiontest.Caller("admin")
	who.TenantID = "x"
	_, err := s.Rollback(t.Context(), who, version)
	assert.Error(t, err)
}
