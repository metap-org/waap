// Layer: APP · authz. What a role held on a zone group or a zone reaches, worked out per request.

package zonegroup

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/rolestore"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/waap/model"
)

// Roles reads and revokes the roles held on zones and zone groups.
type Roles struct{ Router *tenancy.Router }

// Effective turns the scoped roles assigned to a caller into those that count (ADR-0059): a role on
// a group is also that role on each zone in the group now, and a role on a zone covers what
// happened to the zone in the account it is in. metap asks on every request and caches nothing, so
// a zone moved between groups changes hands at once.
//
// admin on a group or a zone counts for nothing: removing a zone, transferring it and single
// sign-on are the account's. A role on a zone that is gone is dropped.
//
// A caller with no role on a group or a zone costs no query, others one.
func (r Roles) Effective(
	ctx context.Context,
	tenant uuid.UUID,
	assigned []permission.ScopedRole,
) ([]permission.ScopedRole, error) {
	wide, narrow := split(assigned)
	if len(narrow) == 0 {
		return wide, nil
	}
	zones, err := r.zones(ctx, tenant, narrow)
	if err != nil {
		return nil, err
	}
	return append(wide, expand(narrow, zones)...), nil
}

// split parts the roles that count as they are from those on groups and zones, dropping what counts
// for nothing.
func split(assigned []permission.ScopedRole) (wide, narrow []permission.ScopedRole) {
	wide = make([]permission.ScopedRole, 0, len(assigned))
	for _, sr := range assigned {
		if sr.ScopeType != model.ScopeZoneGroup && sr.ScopeType != model.ScopeZone {
			wide = append(wide, sr)
			continue
		}
		id, err := uuid.Parse(sr.ScopeID)
		if err != nil || sr.Role == permission.RoleAdmin {
			continue
		}
		sr.ScopeID = id.String()
		narrow = append(narrow, sr)
	}
	return wide, narrow
}

// expand is what roles on groups and zones reach, given the zones there are.
func expand(narrow []permission.ScopedRole, zones []zoneRef) []permission.ScopedRole {
	byScope := map[permission.ScopeRef][]zoneRef{}
	for _, z := range zones {
		for _, ref := range []permission.ScopeRef{
			{
				Type: model.ScopeZone,
				ID:   z.id,
			},
			{
				Type: model.ScopeZoneGroup,
				ID:   z.group,
			},
		} {
			byScope[ref] = append(byScope[ref], z)
		}
	}
	var out []permission.ScopedRole
	for _, sr := range narrow {
		if sr.ScopeType == model.ScopeZoneGroup {
			out = append(out, sr) // the group itself: its name, and new zones in it
		}
		for _, z := range byScope[permission.ScopeRef{
			Type: sr.ScopeType,
			ID:   sr.ScopeID,
		}] {
			out = append(out,
				permission.ScopedRole{
					Role:      sr.Role,
					ScopeType: model.ScopeZone,
					ScopeID:   z.id,
				},
				permission.ScopedRole{
					Role:      sr.Role,
					ScopeType: model.ScopeZoneHistory,
					ScopeID:   model.ZoneHistoryID(z.account, z.id),
				})
		}
	}
	return out
}

// zoneRef is a zone with the account and the group it is in now; empty when it has none.
type zoneRef struct{ id, account, group string }

// zones finds the zones that roles on groups and zones name.
func (r Roles) zones(
	ctx context.Context,
	tenant uuid.UUID,
	narrow []permission.ScopedRole,
) ([]zoneRef, error) {
	pool, err := r.Router.PoolFor(ctx, tenant)
	if err != nil {
		return nil, err
	}
	ids := map[string][]string{}
	for _, sr := range narrow {
		ids[sr.ScopeType] = append(ids[sr.ScopeType], sr.ScopeID)
	}
	rows, err := pool.Query(ctx, `
		SELECT id::text, coalesce("accountId"::text, ''), coalesce("zoneGroupId"::text, '')
		FROM waf_zones
		WHERE NOT deleted AND (id = ANY($1::uuid[]) OR "zoneGroupId" = ANY($2::uuid[]))`,
		ids[model.ScopeZone], ids[model.ScopeZoneGroup])
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (zoneRef, error) {
		var z zoneRef
		return z, row.Scan(&z.id, &z.account, &z.group)
	})
}

// parentQuery finds the account of a group or a zone, by scope type.
var parentQuery = map[string]string{
	model.ScopeZoneGroup: `SELECT "accountId"::text FROM waf_zone_groups WHERE id = $1 AND NOT deleted`,
	model.ScopeZone: `SELECT coalesce("accountId"::text, '') FROM waf_zones
		WHERE id = $1 AND NOT deleted`,
}

// Parent is the account a zone group or a zone is in now, whose admins manage who holds a role on it;
// the zero ScopeRef for any other scope, and for a record that does not exist.
func (r Roles) Parent(
	ctx context.Context,
	tenant uuid.UUID,
	scope permission.ScopeRef,
) (permission.ScopeRef, error) {
	id, err := uuid.Parse(scope.ID)
	query, inAccount := parentQuery[scope.Type]
	if err != nil || !inAccount {
		return permission.ScopeRef{}, nil
	}
	pool, err := r.Router.PoolFor(ctx, tenant)
	if err != nil {
		return permission.ScopeRef{}, err
	}
	var account string
	err = pool.QueryRow(ctx, query, id).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && account == "" {
		return permission.ScopeRef{}, nil
	}
	return permission.ScopeRef{
		Type: model.ScopeAccount,
		ID:   account,
	}, err
}

// accountsQuery finds the accounts named or holding a named zone or group, and every scope in them.
const accountsQuery = `
	WITH account AS (
		SELECT unnest($1::uuid[]) AS id
		UNION SELECT "accountId" FROM waf_zones WHERE id = ANY($2::uuid[]) AND NOT deleted
		UNION SELECT "accountId" FROM waf_zone_groups WHERE id = ANY($3::uuid[]) AND NOT deleted
	)
	SELECT $4::text, id::text FROM account WHERE id IS NOT NULL
	UNION ALL
	SELECT $5::text, z.id::text FROM waf_zones z JOIN account a ON z."accountId" = a.id
	WHERE NOT z.deleted
	UNION ALL
	SELECT $6::text, g.id::text FROM waf_zone_groups g JOIN account a ON g."accountId" = a.id
	WHERE NOT g.deleted`

// InAccountsOf is the accounts rc has a role in, on the account or on something in it, with every
// zone and group they hold now: whoever holds a role on one of these shares an account with rc.
func (r Roles) InAccountsOf(
	ctx context.Context,
	rc *permission.RequestContext,
) ([]permission.ScopeRef, error) {
	ids := map[string][]uuid.UUID{}
	for _, sr := range rc.ScopedRoles {
		// What happened to a zone (ScopeZoneHistory) has no id of its own; the zone's role comes with it.
		if id, err := uuid.Parse(sr.ScopeID); err == nil {
			ids[sr.ScopeType] = append(ids[sr.ScopeType], id)
		}
	}
	accounts, zones, groups := ids[model.ScopeAccount], ids[model.ScopeZone], ids[model.ScopeZoneGroup]
	if len(accounts)+len(zones)+len(groups) == 0 {
		return nil, nil
	}
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return nil, err
	}
	pool, err := r.Router.PoolFor(ctx, tenant)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, accountsQuery, accounts, zones, groups,
		model.ScopeAccount, model.ScopeZone, model.ScopeZoneGroup)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[permission.ScopeRef])
}

// RevokeOn takes away every role held on one zone or group, in the unit of work of ctx when there is
// one.
func (r Roles) RevokeOn(ctx context.Context, rc *permission.RequestContext, scopeType string,
	id uuid.UUID,
) error {
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return err
	}
	tx, err := r.Router.Begin(ctx, tenant)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // no effect after the commit
	if err := rolestore.RevokeScopedRolesOnScope(
		ctx, tx, tenant, scopeType, id.String(),
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
