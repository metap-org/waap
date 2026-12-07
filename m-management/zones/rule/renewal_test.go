package rule

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEffectKey(t *testing.T) {
	assert.Empty(t, effectKey(model.DdosPolicies, nil))
	assert.Empty(t, effectKey(model.FirewallRules, action.Object{"action": []byte("{")}))
}

// What has no comparable effect is never a renewal.
func TestOnlyRulesWithAnEffectCanBeRenewals(t *testing.T) {
	renews, err := NewService(
		Deps{},
	).renewsTemporaryRule(t.Context(), uuid.New(), model.DdosPolicies, nil, actiontest.Caller())
	require.NoError(t, err)
	assert.False(t, renews)
}
