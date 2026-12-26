// Layer: APP · service.

// Package approvers counts who could approve a policy change (the port account.Approvers).

package approvers

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
)

// From counts the active people who may change firewall rules: through a system-wide role, or a
// role held in the account in question.
func From(state *web.State) guard.ApproverCounter {
	return New(storedDirectory{state}, state.Permissions)
}

// New is From over any directory.
func New(directory Directory, permissions *permission.PermissionService) guard.ApproverCounter {
	return counter{
		directory:   directory,
		permissions: permissions,
	}
}

type counter struct {
	directory   Directory
	permissions *permission.PermissionService
}

func (a counter) CountApprovers(
	ctx context.Context,
	accountID uuid.UUID,
	rc *permission.RequestContext,
) (int, error) {
	ids, err := a.ApproverIDs(ctx, accountID, rc)
	return len(ids), err
}

func (a counter) ApproverIDs(
	ctx context.Context,
	accountID uuid.UUID,
	rc *permission.RequestContext,
) ([]uuid.UUID, error) {
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return nil, err
	}
	roles, err := a.directory.RolesHeld(ctx, tenant, accountID)
	if err != nil {
		return nil, err
	}
	var may []uuid.UUID
	for user, held := range roles {
		as := &permission.RequestContext{
			TenantID: rc.TenantID,
			UserID:   user.String(),
			Roles:    held,
			HasRoles: true,
		}
		decision, err := a.permissions.CanUpdateEntity(ctx, as, model.FirewallRules)
		if err != nil {
			return nil, err
		}
		if decision.Allowed {
			may = append(may, user)
		}
	}
	if len(may) == 0 {
		return nil, nil
	}
	return a.directory.Active(ctx, tenant, may)
}
