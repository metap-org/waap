package zonehistory_test

import (
	"strings"
	"testing"

	"github.com/metap-org/waap/m-management/zonehistory"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The field a record is stored with and the scope a caller is given have to be written the same way.
func TestTheFieldAndTheScopeIDAgree(t *testing.T) {
	field, scope := zonehistory.Field(), zonehistory.Scope()
	assert.Equal(t, model.ScopeZoneHistory, scope.Type)
	assert.Equal(t, field.Name, scope.Field)
	require.NotNil(t, field.Computed)
	computed := strings.NewReplacer("{accountId}", "a", "{zoneId}", "z").
		Replace(field.Computed.Expression)
	assert.Equal(t, model.ZoneHistoryID("a", "z"), computed)
}
