package zones_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("EDGE_CNAME_TARGET", "edge.test")
	t.Setenv("ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("EDGE_EGRESS_ADDRESSES", "198.51.100.0/24,203.0.113.9")
	cfg := zones.LoadConfig()
	assert.Equal(t, []string{"198.51.100.0/24", "203.0.113.9"}, cfg.EdgeEgressAddresses)
	assert.Equal(t, "edge.test", cfg.EdgeCNAMETarget)
	assert.True(t, cfg.AllowPrivateTargets)
}

// Presets named by the operator have to be there; without a file there are none.
func TestLoadCDNPresets(t *testing.T) {
	t.Setenv("CDN_PRESETS_FILE", "")
	_, err := zones.LoadCDNPresets()
	require.NoError(t, err)
	t.Setenv("CDN_PRESETS_FILE", t.TempDir()+"/missing.json")
	_, err = zones.LoadCDNPresets()
	require.Error(t, err)
}

// Every guarded entity is wired to the service that guards it: each refuses its own case.
func TestGuardedWiresEveryEntity(t *testing.T) {
	records := &actiontest.Records{}
	backend, who := zones.Guarded(records, nil, nil, nil), actiontest.Caller("admin")
	claim := action.Object{model.FieldVerificationStatus: []byte(`"verified"`)}
	for entity, data := range map[string]action.Object{
		model.Zones:          claim,
		model.Domains:        claim,
		model.IPAccessLists:  {model.FieldValue: []byte(`"nonsense"`)},
		model.FirewallRules:  {model.FieldMatchCondition: []byte(`7`)},
		model.ChangeRequests: nil,
	} {
		_, err := backend.Create(t.Context(), entity, data, who, nil)
		assert.Error(t, err, entity)
	}
	records.Store(model.Accounts, uuid.New(), map[string]any{"changeControl": "review"})
	_, err := backend.Create(t.Context(), model.DdosPolicies, nil, who, nil)
	assert.Equal(t, 409, actiontest.Status(err))
	assert.Empty(t, records.Log())

	id := uuid.New()
	records.Store(model.Accounts, id, nil)
	records.Store(
		model.Zones,
		uuid.New(),
		map[string]any{"accountId": id.String(), "status": "active"},
	)
	_, err = backend.Transition(
		t.Context(),
		model.Accounts,
		id,
		action.Move{
			Action:          model.AccountClose,
			ExpectedVersion: 1,
		},
		nil,
		who,
		nil,
	)
	assert.Equal(t, 409, actiontest.Status(err))
}
