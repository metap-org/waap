//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/rolestore"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/web"
	alertentities "github.com/metap-org/waap/m-management/alerting/entities"
	scanentities "github.com/metap-org/waap/m-management/scanning/entities"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/configversion"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/m-management/zones/zonegroup"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// everything is a role that may do anything an entity permission allows, so what stops its holder
// in these tests is only where they hold it.
const everything = "everything"

// groupEntities are the entities a role on a zone or its group reaches (design 17, section 5).
var groupEntities = []string{
	model.Zones, model.FirewallRules, model.DdosPolicies, model.IPAccessLists,
	model.ChangeRequests, model.ConfigVersions, model.PolicyVersions,
	model.ScanJobs, model.ScanFindings, model.Incidents,
}

type groupFixture struct {
	t       *testing.T
	ctx     context.Context
	state   *web.State
	backend *guard.Backend
	zones   *zone.Service
	roles   zonegroup.Roles
	admin   *permission.RequestContext
	tenant  uuid.UUID
}

func newGroupFixture(t *testing.T) *groupFixture {
	t.Helper()
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	for _, def := range []metadata.EntityDefinition{
		scanentities.ScanFindingEntity(), alertentities.IncidentEntity(),
	} {
		require.NoError(t, registry.Register(def))
		_, err := reconciler.ReconcileWithScope(t.Context(), pool, uuid.Nil, def, nil,
			reconciler.ScopeAllTenants)
		require.NoError(t, err, def.Name)
	}
	state, _ := newTestState(t, pool, registry)
	tenant := uuid.New()
	f := &groupFixture{
		t:      t,
		ctx:    t.Context(),
		state:  state,
		zones:  zoneService(state, nil),
		roles:  zonegroup.Roles{Router: state.Router},
		admin:  adminContext(tenant, uuid.New()),
		tenant: tenant,
	}
	f.backend = zones.GuardedWith(state.Crud, zones.Options{
		Locks:       state.Router,
		Permissions: state.Permissions,
		Roles:       f.roles,
		Sink:        action.NewSink(state.Router),
	})
	for _, entity := range append([]string{model.ZoneGroups, model.Accounts}, groupEntities...) {
		actions := []string{"read", "create", "update", "delete", "transition"}
		if entity == model.Accounts {
			actions = []string{"read"}
		}
		var grants []permission.RoleActionGrant
		for _, a := range actions {
			grants = append(grants, permission.RoleActionGrant{
				Role:    everything,
				HasRole: true,
				Action:  a,
			})
		}
		_, err := state.Permissions.SyncBasicPolicies(f.ctx, tenant, entity, grants, nil)
		require.NoError(t, err)
	}
	return f
}

// grant gives a new person roles, stored the way the admin API stores them.
func (f *groupFixture) grant(held ...permission.ScopedRole) uuid.UUID {
	f.t.Helper()
	user := uuid.New()
	pool, err := f.state.Router.PoolFor(f.ctx, f.tenant)
	require.NoError(f.t, err)
	for _, sr := range held {
		require.NoError(
			f.t,
			rolestore.AssignScopedRole(f.ctx, pool, f.tenant, user, sr, nil),
		)
	}
	return user
}

// request is the caller as one request of theirs sees them: the roles stored now, worked out now.
func (f *groupFixture) request(user uuid.UUID) *permission.RequestContext {
	f.t.Helper()
	pool, err := f.state.Router.PoolFor(f.ctx, f.tenant)
	require.NoError(f.t, err)
	assigned, err := rolestore.ScopedRolesForUser(f.ctx, pool, f.tenant, user)
	require.NoError(f.t, err)
	effective, err := f.roles.Effective(f.ctx, f.tenant, assigned)
	require.NoError(f.t, err)
	return &permission.RequestContext{
		TenantID:    f.tenant.String(),
		UserID:      user.String(),
		HasRoles:    true,
		ScopedRoles: effective,
	}
}

func on(scopeType string, id uuid.UUID) permission.ScopedRole {
	return permission.ScopedRole{
		Role:      everything,
		ScopeType: scopeType,
		ScopeID:   id.String(),
	}
}

func (f *groupFixture) create(entity string, data map[string]any) uuid.UUID {
	f.t.Helper()
	r, err := f.backend.Create(f.ctx, entity, f.object(data), f.admin, nil)
	require.NoError(f.t, err, entity)
	return r.ID
}

func (f *groupFixture) object(data map[string]any) action.Object {
	out := action.Object{}
	for k, v := range data {
		out[k] = jsonMarshal(f.t, v)
	}
	return out
}

func (f *groupFixture) account() uuid.UUID {
	return f.create(model.Accounts, map[string]any{
		"name": "Acme",
		"slug": "a-" + uuid.NewString()[:8],
	})
}

func (f *groupFixture) group(account uuid.UUID, name string) uuid.UUID {
	return f.create(model.ZoneGroups, map[string]any{
		"accountId": account.String(),
		"name":      name,
	})
}

func newZone(account, group uuid.UUID) map[string]any {
	data := map[string]any{
		"hostname":       uuid.NewString()[:8] + ".example.test",
		"originAddress":  "203.0.113.1",
		"protectionMode": "monitor",
	}
	if account != uuid.Nil {
		data["accountId"] = account.String()
	}
	if group != uuid.Nil {
		data["zoneGroupId"] = group.String()
	}
	return data
}

// history gives a zone one record of every entity of groupEntities, and returns them by entity.
func (f *groupFixture) history(zoneID, account uuid.UUID) map[string]uuid.UUID {
	f.t.Helper()
	raw := func(entity string, data map[string]any) uuid.UUID {
		data["zoneId"] = zoneID.String()
		data["accountId"] = account.String()
		r, err := f.state.Crud.Create(f.ctx, entity, f.object(data), f.admin, nil)
		require.NoError(f.t, err, entity)
		return r.ID
	}
	out := map[string]uuid.UUID{
		model.Zones: zoneID,
		model.FirewallRules: raw(model.FirewallRules, map[string]any{
			"name":           "r",
			"enabled":        true,
			"priority":       1,
			"ruleType":       "waf",
			"action":         "block",
			"matchCondition": map[string]any{"field": "uri.path", "op": "eq", "value": "/x"},
		}),
		model.DdosPolicies: raw(model.DdosPolicies, map[string]any{
			"sensitivity":          "medium",
			"requestRateThreshold": 100,
			"burstWindow":          10,
			"action":               "block",
			"priority":             1,
			"enabled":              true,
		}),
		model.IPAccessLists: raw(model.IPAccessLists, map[string]any{
			"type":  "blacklist",
			"value": "203.0.113.9",
		}),
		model.ChangeRequests: raw(model.ChangeRequests, map[string]any{
			"title":      "c",
			"status":     model.ChangeDraft,
			"operations": []any{},
			"authorId":   uuid.NewString(),
		}),
		model.ConfigVersions: raw(model.ConfigVersions, map[string]any{
			"number":         1,
			"contentVersion": 1,
			"sources":        map[string]any{},
			"compiled":       map[string]any{},
		}),
		model.PolicyVersions: raw(model.PolicyVersions, map[string]any{
			"number":   1,
			"source":   "change",
			"snapshot": map[string]any{},
		}),
		model.ScanJobs: raw(model.ScanJobs, map[string]any{"scanType": "quickScan"}),
		model.Incidents: raw(model.Incidents, map[string]any{
			"title":    "i",
			"severity": "low",
		}),
	}
	out[model.ScanFindings] = raw(model.ScanFindings, map[string]any{
		"scanJobId": out[model.ScanJobs].String(),
		"severity":  "low",
		"category":  "x",
		"endpoint":  "/",
	})
	return out
}

// reaches says whether who can read, list, count and delete-or-update each record: always all or
// none of them.
func (f *groupFixture) reaches(who *permission.RequestContext, records map[string]uuid.UUID) bool {
	f.t.Helper()
	first := true
	var reach bool
	for _, entity := range groupEntities {
		id := records[entity]
		_, err := f.backend.Get(f.ctx, entity, id, who)
		got := err == nil
		if first {
			reach, first = got, false
		}
		require.Equal(f.t, reach, got, "read %s: %v", entity, err)

		if len(who.ScopedRoles) == 0 {
			_, err = f.backend.List(f.ctx, entity, query.ListInput{Limit: 100}, who)
			require.Error(f.t, err, "a caller with no role left lists nothing: %s", entity)
			continue
		}
		many, err := f.backend.GetMany(f.ctx, entity, []uuid.UUID{id}, who)
		require.NoError(f.t, err)
		require.Equal(f.t, reach, len(many) == 1 && many[0].Record.ID == id, "batch %s", entity)

		page, err := f.backend.List(f.ctx, entity, query.ListInput{
			Limit:     100,
			WithTotal: true,
		}, who)
		require.NoError(f.t, err)
		listed := false
		for _, r := range page.Data {
			listed = listed || r.ID == id
		}
		require.Equal(f.t, reach, listed, "list %s", entity)
		require.EqualValues(f.t, len(page.Data), *page.Page.Total, "count %s", entity)

		if !reach {
			stored, err := f.state.Crud.Get(f.ctx, entity, id, f.admin)
			require.NoError(f.t, err)
			_, err = f.state.Crud.Update(f.ctx, entity, id, stored.Record.Version,
				action.Object{}, who, nil)
			require.Error(f.t, err, "write %s", entity)
			_, err = f.state.Crud.Delete(f.ctx, entity, id, stored.Record.Version, who, nil)
			require.Error(f.t, err, "delete %s", entity)
		}
	}
	return reach
}

// Design 17, section 10: whoever holds a role on a group, or on one zone, reaches what belongs to
// those zones and nothing else, entity by entity; a zone that leaves the group is out of reach on
// the next request.
func TestARoleOnAZoneGroupReachesItsZonesOnly(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	sales, blogs := f.group(account, "Sales"), f.group(account, "Blogs")
	shop := f.create(model.Zones, newZone(account, sales))
	blog := f.create(model.Zones, newZone(account, blogs))
	loose := f.create(model.Zones, newZone(account, uuid.Nil))
	shopRecords, blogRecords := f.history(shop, account), f.history(blog, account)
	looseRecords := f.history(loose, account)
	global := f.create(model.FirewallRules, map[string]any{
		"name":           "everywhere",
		"enabled":        true,
		"priority":       1,
		"ruleType":       "waf",
		"action":         "block",
		"matchCondition": map[string]any{"field": "uri.path", "op": "eq", "value": "/x"},
	})

	an := f.grant(on(model.ScopeZoneGroup, sales), on(model.ScopeZone, loose))
	who := f.request(an)
	assert.True(t, f.reaches(who, shopRecords), "through the group")
	assert.True(t, f.reaches(who, looseRecords), "through a role on the zone itself")
	assert.False(t, f.reaches(who, blogRecords), "another group of the same account")
	_, err := f.backend.Get(f.ctx, model.FirewallRules, global, who)
	require.Error(t, err, "a rule for every zone")
	_, err = f.backend.Get(f.ctx, model.Accounts, account, who)
	require.Error(t, err, "nor the account")
	_, err = f.backend.Get(f.ctx, model.ZoneGroups, sales, who)
	require.NoError(t, err, "their own group's name")
	_, err = f.backend.Get(f.ctx, model.ZoneGroups, blogs, who)
	require.Error(t, err)

	// They write what is theirs, and cannot carry it to a zone that is not.
	rule, err := f.backend.Get(f.ctx, model.FirewallRules, shopRecords[model.FirewallRules], who)
	require.NoError(t, err)
	updated, err := f.backend.Update(f.ctx, model.FirewallRules, rule.Record.ID,
		rule.Record.Version, f.object(map[string]any{"priority": 2}), who, nil)
	require.NoError(t, err)
	_, err = f.backend.Update(f.ctx, model.FirewallRules, rule.Record.ID, updated.Version,
		f.object(map[string]any{"zoneId": blog.String()}), who, nil)
	require.Error(t, err)

	// Which group a zone is in is not theirs to change, by the action or as a field.
	_, err = f.zones.SetZoneGroup(f.ctx, who, shop, zone.ZoneGroupInput{
		ZoneGroupID: blogs.String(),
	})
	require.Equal(t, 403, status(t, err))
	stored, err := f.backend.Get(f.ctx, model.Zones, shop, who)
	require.NoError(t, err)
	_, err = f.backend.Update(f.ctx, model.Zones, shop, stored.Record.Version,
		f.object(map[string]any{"zoneGroupId": nil}), who, nil)
	require.Error(t, err)
	_, err = f.backend.Update(f.ctx, model.Zones, shop, stored.Record.Version,
		f.object(map[string]any{"zoneGroupId": blogs.String()}), f.admin, nil)
	require.Error(t, err, "nor an admin's, as a field")

	// Whoever manages the account's groups moves the zone, and the next request shows it.
	manager := f.request(f.grant(on(model.ScopeAccount, account)))
	_, err = f.zones.SetZoneGroup(f.ctx, manager, shop, zone.ZoneGroupInput{
		ZoneGroupID: blogs.String(),
	})
	require.NoError(t, err)
	assert.False(t, f.reaches(f.request(an), shopRecords), "the zone left the group")
	other := f.group(f.account(), "Elsewhere")
	_, err = f.zones.SetZoneGroup(f.ctx, f.admin, shop, zone.ZoneGroupInput{
		ZoneGroupID: other.String(),
	})
	require.Equal(t, 422, status(t, err), "a group of another account")
}

// The admin role on a group or a zone counts for nothing (ADR-0059, decision 3).
func TestAdminOnAZoneGroupIsNobody(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	group := f.group(account, "G")
	id := f.create(model.Zones, newZone(account, group))
	for _, held := range []permission.ScopedRole{
		on(model.ScopeZoneGroup, group), on(model.ScopeZone, id),
	} {
		held.Role = permission.RoleAdmin
		who := f.request(f.grant(held))
		assert.Empty(t, who.ScopedRoles)
		_, err := f.zones.Remove(f.ctx, who, id)
		require.Error(t, err)
		_, err = f.zones.OfferTransfer(f.ctx, who, id)
		require.Error(t, err)
	}
}

// Somebody with a role on a group adds zones to it: they name the group, the account comes from it.
func TestCreatingAZoneInAGroup(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	mine, theirs := f.group(account, "Mine"), f.group(account, "Theirs")
	who := f.request(f.grant(on(model.ScopeZoneGroup, mine)))
	create := func(account, group uuid.UUID) (action.Record, error) {
		return f.backend.Create(f.ctx, model.Zones, f.object(newZone(account, group)), who, nil)
	}

	made, err := create(uuid.Nil, mine)
	require.NoError(t, err)
	assert.Equal(t, account.String(), jsonString0(made.Data["accountId"]))
	assert.Equal(t, mine.String(), jsonString0(made.Data["zoneGroupId"]))

	_, err = create(uuid.Nil, uuid.Nil)
	assert.Equal(t, 422, status(t, err), "they have to name a group")
	_, err = create(uuid.Nil, theirs)
	assert.Equal(t, 422, status(t, err), "a group of somebody else")
	_, err = create(f.account(), mine)
	assert.Equal(t, 422, status(t, err), "an account that is not the group's")

	// A role that creates zones in the account, but may not manage its groups, puts none in one.
	_, err = f.state.Permissions.SyncBasicPolicies(f.ctx, f.tenant, model.Zones,
		[]permission.RoleActionGrant{
			{Role: everything, HasRole: true, Action: "read"},
			{Role: everything, HasRole: true, Action: "create"},
			{Role: "onboarder", HasRole: true, Action: "read"},
			{Role: "onboarder", HasRole: true, Action: "create"},
		}, nil)
	require.NoError(t, err)
	_, err = f.state.Permissions.SyncBasicPolicies(f.ctx, f.tenant, model.Accounts,
		[]permission.RoleActionGrant{{Role: "onboarder", HasRole: true, Action: "read"}}, nil)
	require.NoError(t, err)
	onboarder := on(model.ScopeAccount, account)
	onboarder.Role = "onboarder"
	who = f.request(f.grant(onboarder))
	_, err = create(account, mine)
	assert.Equal(t, 422, status(t, err))
	_, err = create(account, uuid.Nil)
	require.NoError(t, err)
}

// A group goes away only when no zone is in it, and takes the roles held on it with it.
func TestDeletingAZoneGroup(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	group := f.group(account, "G")
	_, err := f.backend.Create(f.ctx, model.ZoneGroups, f.object(map[string]any{
		"accountId": account.String(),
		"name":      " G ",
	}), f.admin, nil)
	require.Error(t, err, "a name is used once in an account")
	id := f.create(model.Zones, newZone(account, group))
	user := f.grant(on(model.ScopeZoneGroup, group))
	remove := func() error {
		g, err := f.backend.Get(f.ctx, model.ZoneGroups, group, f.admin)
		require.NoError(t, err)
		_, err = f.backend.Delete(f.ctx, model.ZoneGroups, group, g.Record.Version, f.admin, nil)
		return err
	}
	assert.Equal(t, model.ErrZoneGroupNotEmpty, code(t, remove()))
	assert.NotEmpty(t, f.request(user).ScopedRoles, "and nothing was taken away")

	_, err = f.zones.Remove(f.ctx, f.admin, id)
	require.NoError(t, err)
	require.NoError(t, remove(), "a removed zone does not hold the group")
	assert.Empty(t, f.request(user).ScopedRoles)
	_, err = f.zones.Restore(f.ctx, f.admin, id)
	require.NoError(t, err)
	z, err := f.backend.Get(f.ctx, model.Zones, id, f.admin)
	require.NoError(t, err)
	assert.Empty(t, jsonString0(z.Record.Data["zoneGroupId"]), "restored in no group")
}

// The admins of an account manage who holds a role on its groups and zones, and on nobody else's.
func TestTheAccountAZoneOrAGroupIsIn(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	group := f.group(account, "G")
	in := f.create(model.Zones, newZone(account, uuid.Nil))
	parent := func(scopeType, id string) permission.ScopeRef {
		got, err := f.roles.Parent(f.ctx, f.tenant, permission.ScopeRef{
			Type: scopeType,
			ID:   id,
		})
		require.NoError(t, err)
		return got
	}
	want := permission.ScopeRef{
		Type: model.ScopeAccount,
		ID:   account.String(),
	}
	assert.Equal(t, want, parent(model.ScopeZoneGroup, group.String()))
	assert.Equal(t, want, parent(model.ScopeZone, in.String()))

	for name, scope := range map[string][2]string{
		"a zone id as a group":    {model.ScopeZoneGroup, in.String()},
		"no such zone":            {model.ScopeZone, uuid.NewString()},
		"not an id":               {model.ScopeZone, "x"},
		"another kind of scope":   {model.ScopeAccount, account.String()},
		"what happened to a zone": {model.ScopeZoneHistory, model.ZoneHistoryID(account.String(), in.String())},
	} {
		assert.Zero(t, parent(scope[0], scope[1]), name)
	}
	_, err := f.backend.Delete(f.ctx, model.ZoneGroups, group, 1, f.admin, nil)
	require.NoError(t, err)
	assert.Zero(t, parent(model.ScopeZoneGroup, group.String()), "a deleted group")
}

// Who shares an account with someone, wherever in it their role is held; another account's people
// never do (GET /tenant-users).
func TestThePeopleOfAnAccount(t *testing.T) {
	f := newGroupFixture(t)
	account, other := f.account(), f.account()
	group := f.group(account, "G")
	zone := f.create(model.Zones, newZone(account, uuid.Nil))
	elsewhere := f.create(model.Zones, newZone(other, uuid.Nil))
	ref := func(scopeType string, id uuid.UUID) permission.ScopeRef {
		return permission.ScopeRef{
			Type: scopeType,
			ID:   id.String(),
		}
	}
	whole := []permission.ScopeRef{
		ref(model.ScopeAccount, account), ref(model.ScopeZoneGroup, group),
		ref(model.ScopeZone, zone),
	}
	seen := func(held ...permission.ScopeRef) []permission.ScopeRef {
		rc := &permission.RequestContext{TenantID: f.tenant.String()}
		for _, s := range held {
			rc.ScopedRoles = append(rc.ScopedRoles, permission.ScopedRole{
				Role:      "viewer",
				ScopeType: s.Type,
				ScopeID:   s.ID,
			})
		}
		got, err := f.roles.InAccountsOf(f.ctx, rc)
		require.NoError(t, err)
		return got
	}
	for _, held := range whole {
		assert.ElementsMatch(t, whole, seen(held), held.Type)
	}
	assert.ElementsMatch(t, []permission.ScopeRef{
		ref(model.ScopeAccount, other), ref(model.ScopeZone, elsewhere),
	}, seen(ref(model.ScopeZone, elsewhere)))
	assert.Empty(t, seen(ref(model.ScopeZone, uuid.New())), "a zone that is gone")
	assert.Empty(t, seen())
}

// A zone that goes to another account leaves its group and the roles held on it, and what happened
// before stays out of reach of whoever the new account lets in (OQ-94).
func TestATransferredZoneLeavesItsGroup(t *testing.T) {
	f := newGroupFixture(t)
	seller, buyer := f.account(), f.account()
	group := f.group(seller, "G")
	id := f.create(model.Zones, newZone(seller, group))
	records := f.history(id, seller)
	throughGroup := f.grant(on(model.ScopeZoneGroup, group))
	throughZone := f.grant(on(model.ScopeZone, id))
	require.True(t, f.reaches(f.request(throughGroup), records))

	offer, err := f.zones.OfferTransfer(f.ctx, f.admin, id)
	require.NoError(t, err)
	_, err = f.zones.AcceptTransfer(f.ctx, f.admin, zone.AcceptTransferInput{
		Code:      offer.Code,
		AccountID: buyer.String(),
	})
	require.NoError(t, err)
	assert.False(t, f.reaches(f.request(throughGroup), records))
	assert.False(t, f.reaches(f.request(throughZone), records))

	team := f.group(buyer, "Team")
	_, err = f.zones.SetZoneGroup(f.ctx, f.admin, id, zone.ZoneGroupInput{
		ZoneGroupID: team.String(),
	})
	require.NoError(t, err)
	who := f.request(f.grant(on(model.ScopeZoneGroup, team)))
	_, err = f.backend.Get(f.ctx, model.FirewallRules, records[model.FirewallRules], who)
	require.NoError(t, err, "the policy came along")
	for _, entity := range []string{
		model.ChangeRequests, model.ConfigVersions, model.PolicyVersions,
		model.ScanJobs, model.ScanFindings, model.Incidents,
	} {
		_, err = f.backend.Get(f.ctx, entity, records[entity], who)
		require.Error(t, err, "%s stays with the seller", entity)
	}
}

// A config version holds the rules for every zone too: whoever reads it through a group is not shown
// them, a person of the account is.
func TestCommonRulesInAConfigVersion(t *testing.T) {
	f := newGroupFixture(t)
	account := f.account()
	group := f.group(account, "G")
	id := f.create(model.Zones, newZone(account, group))
	secret := map[string]any{
		"id":   uuid.NewString(),
		"name": "block the partner",
		"data": map[string]any{},
	}
	own := map[string]any{
		"id":   uuid.NewString(),
		"name": "own",
		"data": map[string]any{},
	}
	b := configversion.New(f.state.Crud, f.state.Router, 0)
	made, err := b.Create(f.ctx, model.ConfigVersions, f.object(map[string]any{
		"zoneId":         id.String(),
		"contentVersion": 1,
		"sources": map[string]any{
			"firewallRules":       []any{own},
			"globalFirewallRules": []any{secret},
		},
		"compiled": map[string]any{"rules": []any{own, secret}},
	}), f.admin, nil)
	require.NoError(t, err)
	member := f.request(f.grant(on(model.ScopeZoneGroup, group)))
	both := f.request(f.grant(on(model.ScopeZoneGroup, group), on(model.ScopeAccount, account)))
	for who, sees := range map[*permission.RequestContext]bool{
		member: false,
		both:   true,
	} {
		got, err := b.Get(f.ctx, model.ConfigVersions, made.ID, who)
		require.NoError(t, err)
		text := string(got.Record.Data["sources"]) + string(got.Record.Data["compiled"])
		assert.Contains(t, text, "own")
		assert.Equal(t, sees, strings.Contains(text, "partner"))
	}
	jql := `compiled ~ "partner"`
	_, err = b.List(f.ctx, model.ConfigVersions, query.ListInput{
		Limit: 1,
		JQL:   &jql,
	}, member)
	require.Equal(t, 403, status(t, err))
}

func status(t *testing.T, err error) int {
	t.Helper()
	se, ok := action.AsError(err)
	require.True(t, ok, "%v", err)
	return int(se.Status)
}
