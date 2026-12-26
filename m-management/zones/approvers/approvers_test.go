package approvers_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/approversmock"
	"github.com/metap-org/waap/m-management/zones/approvers"
	"github.com/metap-org/waap/m-management/zones/guard"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

var (
	analyst, viewer = uuid.New(), uuid.New()
	held            = map[uuid.UUID][]string{analyst: {"security_analyst"}, viewer: {"viewer"}}
)

func newApprovers(
	t *testing.T,
) (guard.ApproverCounter, *approversmock.Directory, *permissiontest.Store) {
	directory, policies := approversmock.NewDirectory(t), &permissiontest.Store{}
	policies.Allow("security_analyst", model.FirewallRules, "update")
	return approvers.New(directory, permission.NewPermissionService(policies)), directory, policies
}

func TestOnlyThoseWhoMayChangeRulesAreCounted(t *testing.T) {
	a, directory, _ := newApprovers(t)
	account, who := uuid.New(), actiontest.Caller("admin")
	directory.EXPECT().RolesHeld(mock.Anything, mock.Anything, account).Return(held, nil)
	directory.EXPECT().
		Active(mock.Anything, mock.Anything, []uuid.UUID{analyst}).
		Return([]uuid.UUID{analyst}, nil)
	n, err := a.CountApprovers(t.Context(), account, who)
	assert.NoError(t, err)
	assert.Equal(t, 1, n)
	ids, err := a.ApproverIDs(t.Context(), account, who)
	assert.NoError(t, err)
	assert.Equal(t, []uuid.UUID{analyst}, ids)
}

func TestNobodyToCount(t *testing.T) {
	a, directory, _ := newApprovers(t)
	directory.EXPECT().
		RolesHeld(mock.Anything, mock.Anything, uuid.Nil).
		Return(map[uuid.UUID][]string{viewer: {"viewer"}}, nil)
	n, err := a.CountApprovers(
		t.Context(),
		uuid.Nil,
		actiontest.Caller("admin"),
	) // Active is not asked
	assert.NoError(t, err)
	assert.Zero(t, n)
}

func TestApproverFailures(t *testing.T) {
	a, directory, policies := newApprovers(t)
	who := actiontest.Caller("admin")

	directory.EXPECT().
		RolesHeld(mock.Anything, mock.Anything, mock.Anything).
		Return(nil, actiontest.ErrDown).
		Once()
	_, err := a.CountApprovers(t.Context(), uuid.Nil, who)
	assert.ErrorIs(t, err, actiontest.ErrDown)

	directory.EXPECT().RolesHeld(mock.Anything, mock.Anything, mock.Anything).Return(held, nil)
	policies.Err = actiontest.ErrDown
	_, err = a.CountApprovers(t.Context(), uuid.Nil, who)
	assert.ErrorIs(t, err, actiontest.ErrDown)

	who.TenantID = "x"
	_, err = a.CountApprovers(t.Context(), uuid.Nil, who)
	assert.Error(t, err)
}

func TestApproversAsMainBuildsThem(t *testing.T) {
	assert.NotNil(t, approvers.From(webtest.New(t).State))
}
