// Layer: APP · adapter. Directory over metap's identity and role tables; needs a database, so it is
// covered by the integration tests and holds no decisions.

package approvers

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/auth/identity"
	"github.com/metap-org/metap/pkg/permission/rolestore"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

type storedDirectory struct{ state *web.State }

func (d storedDirectory) RolesHeld(
	ctx context.Context,
	tenant, accountID uuid.UUID,
) (map[uuid.UUID][]string, error) {
	pool, err := d.state.Router.PoolFor(ctx, tenant)
	if err != nil {
		return nil, err
	}
	assigned, err := rolestore.ListUsers(ctx, pool, tenant)
	if err != nil {
		return nil, err
	}
	roles := map[uuid.UUID][]string{}
	for _, user := range assigned {
		roles[user.UserID] = append(roles[user.UserID], user.Roles...)
	}
	if accountID == uuid.Nil {
		return roles, nil
	}
	scoped, err := rolestore.MembersOfScope(
		ctx,
		pool,
		tenant,
		model.ScopeAccount,
		accountID.String(),
	)
	if err != nil {
		return nil, err
	}
	for _, member := range scoped {
		roles[member.UserID] = append(roles[member.UserID], member.Role)
	}
	return roles, nil
}

func (d storedDirectory) Active(
	ctx context.Context,
	tenant uuid.UUID,
	ids []uuid.UUID,
) ([]uuid.UUID, error) {
	members, _, err := identity.ListMembers(
		ctx,
		d.state.Router.SharedPool(),
		tenant,
		identity.ListQuery{
			IDs:    ids,
			Status: "active",
			Limit:  len(ids),
		},
	)
	out := make([]uuid.UUID, 0, len(members))
	for _, m := range members {
		out = append(out, m.ID)
	}
	return out, err
}
