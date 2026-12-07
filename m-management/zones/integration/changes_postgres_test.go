//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/auth/identity"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/rolestore"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/approvers"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type changeFixture struct {
	t       *testing.T
	ctx     context.Context
	backend *guard.Backend
	state   *web.State
	pool    *pgxpool.Pool
	// admin and second are two tenant admins; viewer holds a role with no rights on the policy.
	admin, second, viewer *permission.RequestContext
	zone                  action.Record
	account               uuid.UUID
}

func newChangeFixture(t *testing.T) *changeFixture {
	t.Helper()
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID, secondID := uuid.New(), uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)

	f := &changeFixture{
		t:       t,
		state:   state,
		pool:    pool,
		ctx:     context.Background(),
		backend: zones.Guarded(state.Crud, nil, state.Router),
		admin:   adminContext(tenantID, userID),
		second:  adminContext(tenantID, secondID),
		viewer: &permission.RequestContext{
			TenantID: tenantID.String(),
			UserID:   uuid.NewString(),
			Roles:    []string{"viewer"},
			HasRoles: true,
		},
	}
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(context.Background(), "DELETE FROM waf_domains WHERE apex_domain = $1", apex)
	})
	var err error
	f.zone, err = f.backend.Create(f.ctx, "waf.zones", action.Object{
		"hostname": jsonMarshal(
			t,
			"shop."+apex,
		),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
	}, f.admin, nil)
	require.NoError(t, err)
	f.account = uuid.MustParse(jsonString0(f.zone.Data["accountId"]))
	return f
}

func (f *changeFixture) control(mode string) {
	f.t.Helper()
	got, err := f.backend.Get(f.ctx, "waf.accounts", f.account, f.admin)
	require.NoError(f.t, err)
	_, err = f.backend.Update(
		f.ctx,
		"waf.accounts",
		f.account,
		got.Record.Version,
		action.Object{"changeControl": jsonMarshal(f.t, mode)},
		f.admin,
		nil,
	)
	require.NoError(f.t, err)
}

// changeService is the change request service the way routes.go builds it, over the fixture's backend.
func (f *changeFixture) changeService() changes.Service {
	return changes.Service{
		Records:     f.state.Crud,
		Policy:      f.backend,
		Permissions: f.state.Permissions,
		Locks:       f.state.Router,
		Sink:        action.NewSink(f.state.Router),
	}
}

// invoke calls the change action name as rc, with input as the client would send it.
func (f *changeFixture) invoke(
	entity, name string,
	id uuid.UUID,
	rc *permission.RequestContext,
	input any,
) (changes.Outcome, error) {
	f.t.Helper()
	raw := []byte("{}")
	if input != nil {
		raw = jsonMarshal(f.t, input)
	}
	into := func(dst any) { f.t.Helper(); require.NoError(f.t, json.Unmarshal(raw, dst)) }
	svc := f.changeService()
	switch name {
	case model.ActionCreateChange:
		var in changes.ProposeInput
		into(&in)
		return svc.Propose(f.ctx, rc, id, in)
	case model.ActionCreateGlobalChange:
		var in changes.ProposeInput
		into(&in)
		return svc.ProposeGlobal(f.ctx, rc, in)
	case model.ActionReviseChange:
		var in changes.ReviseInput
		into(&in)
		return svc.Revise(f.ctx, rc, id, in)
	case model.ActionSubmitChange:
		return svc.Submit(f.ctx, rc, id)
	case model.ActionApproveChange:
		var in changes.DecideInput
		into(&in)
		return svc.Approve(f.ctx, rc, id, in)
	case model.ActionRejectChange:
		var in changes.DecideInput
		into(&in)
		status, err := svc.Reject(f.ctx, rc, id, in)
		return changes.Outcome{
			ID:     status.ID,
			Status: status.Status,
		}, err
	case model.ActionCancelChange:
		status, err := svc.Cancel(f.ctx, rc, id)
		return changes.Outcome{
			ID:     status.ID,
			Status: status.Status,
		}, err
	}
	f.t.Fatalf("no change action %s on %s", name, entity)
	return changes.Outcome{}, nil
}

func (f *changeFixture) propose(
	rc *permission.RequestContext,
	ops ...map[string]any,
) (changes.Outcome, error) {
	return f.invoke(
		"waf.zones",
		"createChangeRequest",
		f.zone.ID,
		rc,
		map[string]any{"title": "Block a source", "operations": ops},
	)
}

func (f *changeFixture) act(
	name, id string,
	rc *permission.RequestContext,
	input any,
) (changes.Outcome, error) {
	return f.invoke("waf.change_requests", name, uuid.MustParse(id), rc, input)
}

func (f *changeFixture) records(entity string) []action.Record {
	f.t.Helper()
	res, err := f.backend.List(f.ctx, entity, query.ListInput{
		Limit:   50,
		Filters: [][2]string{{"zoneId", f.zone.ID.String()}},
	}, f.admin)
	require.NoError(f.t, err)
	return res.Data
}

func (f *changeFixture) changeRequest(id string) action.Record {
	f.t.Helper()
	got, err := f.backend.Get(f.ctx, "waf.change_requests", uuid.MustParse(id), f.admin)
	require.NoError(f.t, err)
	return got.Record
}

func blockOp(ip string) map[string]any {
	return map[string]any{
		"op":     "create",
		"entity": "waf.ip_access_lists",
		"data":   map[string]any{"type": "blacklist", "value": ip, "enabled": true},
	}
}

func code(t *testing.T, err error) string {
	t.Helper()
	se, ok := action.AsError(err)
	require.True(t, ok, "expected a ServiceError, got %v", err)
	return se.Code
}

func TestChangeRequestChangesNothingUntilItIsApproved(t *testing.T) {
	f := newChangeFixture(t)

	draft, err := f.propose(f.admin, blockOp("203.0.113.5"))
	require.NoError(t, err)
	assert.Equal(t, "draft", draft.Status)
	assert.True(t, draft.Check.OK, "%+v", draft.Check)
	require.Len(t, draft.Diff, 1)
	assert.Equal(t, "create", draft.Diff[0].Kind)
	assert.Empty(t, f.records("waf.ip_access_lists"), "the check rolls back")
	assert.Empty(t, f.records("waf.policy_versions"), "the check records no version")

	_, err = f.act("approve", draft.ID, f.admin, nil)
	assert.Equal(t, "change_request_state", code(t, err), "a draft is not approvable")

	submitted, err := f.act("submit", draft.ID, f.admin, nil)
	require.NoError(t, err)
	assert.Equal(t, "pendingReview", submitted.Status)
	assert.Empty(t, f.records("waf.ip_access_lists"))

	published, err := f.act("approve", draft.ID, f.second, map[string]any{"comment": "ok"})
	require.NoError(t, err)
	assert.Equal(t, "published", published.Status)
	require.Len(t, f.records("waf.ip_access_lists"), 1)

	versions := f.records("waf.policy_versions")
	require.Len(t, versions, 2, "a baseline and one version for the whole change")
	var named bool
	for _, v := range versions {
		if jsonString0(v.Data["changeRequestId"]) == draft.ID {
			named = true
			assert.Equal(t, f.second.UserID, jsonString0(v.Data["approvedBy"]))
		}
	}
	assert.True(t, named, "the version names its change request")
	cr := f.changeRequest(draft.ID)
	assert.Equal(t, "approved", jsonString0(cr.Data["decision"]))
	zone, err := f.backend.Get(f.ctx, "waf.zones", f.zone.ID, f.admin)
	require.NoError(t, err)
	assert.JSONEq(
		t,
		"false",
		string(orFalse(zone.Record.Data["hasConfig"])),
		"an IP entry alone is not configuration",
	)

	_, err = f.act("approve", draft.ID, f.second, nil)
	assert.Equal(t, "change_request_state", code(t, err), "published once")
}

func orFalse(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return json.RawMessage("false")
	}
	return raw
}

// Two approvals at once of two changes made against the same policy: one is published, the other is
// stale, whichever comes first.
func TestConcurrentApprovalsPublishOne(t *testing.T) {
	f := newChangeFixture(t)
	var ids []uuid.UUID
	for _, ip := range []string{"203.0.113.5", "203.0.113.6"} {
		draft, err := f.propose(f.admin, blockOp(ip))
		require.NoError(t, err)
		_, err = f.act("submit", draft.ID, f.admin, nil)
		require.NoError(t, err)
		ids = append(ids, uuid.MustParse(draft.ID))
	}
	errs := make(chan error, len(ids))
	for _, id := range ids {
		go func() {
			_, err := f.changeService().Approve(f.ctx, f.second, id, changes.DecideInput{})
			errs <- err
		}()
	}
	var failed []error
	for range ids {
		if err := <-errs; err != nil {
			failed = append(failed, err)
		}
	}
	require.Len(t, failed, 1)
	assert.Equal(t, "change_request_stale", code(t, failed[0]))
	assert.Len(t, f.records("waf.ip_access_lists"), 1)
}

// With a role's own grants (as m-bootstrap gives security_analyst: read every waf entity, write the
// policy entities, no write on zones, versions or change requests), two analysts run a four-eyes
// change that also flips the zone's hasConfig.
func TestSecurityAnalystsRunAFourEyesChange(t *testing.T) {
	f := newChangeFixture(t)
	f.control("fourEyes")
	read := []permission.RoleActionGrant{{Role: "security_analyst", HasRole: true, Action: "read"}}
	write := append([]permission.RoleActionGrant{}, read...)
	for _, a := range []string{"create", "update", "delete"} {
		write = append(write, permission.RoleActionGrant{
			Role:    "security_analyst",
			HasRole: true,
			Action:  a,
		})
	}
	for entity, grants := range map[string][]permission.RoleActionGrant{
		"waf.zones": read, "waf.accounts": read, "waf.policy_versions": read, "waf.change_requests": read,
		"waf.ddos_policies": write, "waf.firewall_rules": write, "waf.ip_access_lists": write,
	} {
		_, err := f.state.Permissions.SyncBasicPolicies(
			f.ctx,
			uuid.MustParse(f.admin.TenantID),
			entity,
			grants,
			nil,
		)
		require.NoError(t, err, entity)
	}
	analyst := func() *permission.RequestContext {
		return &permission.RequestContext{
			TenantID: f.admin.TenantID,
			UserID:   uuid.NewString(),
			Roles:    []string{"security_analyst"},
			HasRoles: true,
		}
	}
	author, approver := analyst(), analyst()

	rule := map[string]any{"op": "create", "entity": "waf.firewall_rules", "data": map[string]any{
		"name":           "Block admin",
		"priority":       10,
		"ruleType":       "waf",
		"action":         "block",
		"enabled":        true,
		"matchCondition": map[string]any{"field": "uri.path", "op": "contains", "value": "/admin"},
	}}
	draft, err := f.propose(author, rule)
	require.NoError(t, err)
	require.True(t, draft.Check.OK, "%+v %+v", draft.Check, draft.Check.Error)
	_, err = f.act("submit", draft.ID, author, nil)
	require.NoError(t, err)
	_, err = f.act("approve", draft.ID, approver, nil)
	require.NoError(t, err)

	assert.Len(t, f.records("waf.firewall_rules"), 1)
	zone, err := f.backend.Get(f.ctx, "waf.zones", f.zone.ID, f.admin)
	require.NoError(t, err)
	assert.JSONEq(t, "true", string(zone.Record.Data["hasConfig"]))
}

func TestTheEmergencyChannelDoesNotRenew(t *testing.T) {
	f := newChangeFixture(t)
	f.control("review")
	temporary := func(ip string) (action.Record, error) {
		return f.backend.Create(f.ctx, "waf.ip_access_lists", action.Object{
			"zoneId": jsonMarshal(
				t,
				f.zone.ID.String(),
			),
			"type":  jsonMarshal(t, "blacklist"),
			"value": jsonMarshal(t, ip),
			"enabled": jsonMarshal(
				t,
				true,
			),
			"expiresAt": jsonMarshal(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)),
		}, f.admin, nil)
	}
	first, err := temporary("203.0.113.5")
	require.NoError(t, err)
	_, err = temporary("203.0.113.5")
	assert.Equal(t, "change_request_required", code(t, err), "a second one next to the first")
	_, err = f.backend.Delete(f.ctx, "waf.ip_access_lists", first.ID, first.Version, f.admin, nil)
	require.NoError(t, err)
	_, err = temporary("203.0.113.5")
	assert.Equal(t, "change_request_required", code(t, err), "lifting it and adding it again")
	_, err = temporary("203.0.113.6")
	require.NoError(t, err, "another source is another emergency")

	rule := func(name string, condition map[string]any) error {
		_, err := f.backend.Create(f.ctx, "waf.firewall_rules", action.Object{
			"zoneId": jsonMarshal(
				t,
				f.zone.ID.String(),
			),
			"name":     jsonMarshal(t, name),
			"priority": jsonMarshal(t, 10),
			"ruleType": jsonMarshal(
				t,
				"waf",
			),
			"action":  jsonMarshal(t, "block"),
			"enabled": jsonMarshal(t, true),
			"matchCondition": jsonMarshal(
				t,
				condition,
			),
			"expiresAt": jsonMarshal(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)),
		}, f.admin, nil)
		return err
	}
	require.NoError(
		t,
		rule("one", map[string]any{"field": "uri.path", "op": "contains", "value": "/admin"}),
	)
	err = rule("renamed", map[string]any{"value": "/admin", "op": "contains", "field": "uri.path"})
	assert.Equal(t, "change_request_required", code(t, err), "the same measure under another name")
}

func TestFourEyesNeedsTwoPeopleWhoCanApprove(t *testing.T) {
	f := newChangeFixture(t)
	tenant := uuid.MustParse(f.admin.TenantID)
	f.backend = zones.GuardedWith(f.state.Crud, nil, f.state.Router, approvers.From(f.state))
	member := func(roles ...string) uuid.UUID {
		m, _, err := identity.AddMember(f.ctx, f.pool, identity.NewMember{
			TenantID: tenant,
			Email:    uuid.NewString() + "@example.test",
			Password: "A-long-test-password-1",
		})
		require.NoError(t, err)
		for _, role := range roles {
			require.NoError(t, rolestore.AssignRole(f.ctx, f.pool, tenant, m.ID, role, nil))
		}
		return m.ID
	}
	setFourEyes := func() error {
		got, err := f.backend.Get(f.ctx, "waf.accounts", f.account, f.admin)
		require.NoError(t, err)
		_, err = f.backend.Update(
			f.ctx,
			"waf.accounts",
			f.account,
			got.Record.Version,
			action.Object{"changeControl": jsonMarshal(t, "fourEyes")},
			f.admin,
			nil,
		)
		return err
	}
	member("admin")
	member("viewer") // may not change rules
	assert.Equal(t, "validation_failed", code(t, setFourEyes()))

	// A role held only in this account counts for it.
	second := member()
	_, err := f.state.Permissions.SyncBasicPolicies(
		f.ctx,
		tenant,
		"waf.firewall_rules",
		[]permission.RoleActionGrant{{Role: "editor", HasRole: true, Action: "update"}},
		nil,
	)
	require.NoError(t, err)
	require.NoError(
		t,
		rolestore.AssignScopedRole(
			f.ctx,
			f.pool,
			tenant,
			second,
			permission.ScopedRole{
				Role:      "editor",
				ScopeType: "account",
				ScopeID:   f.account.String(),
			},
			nil,
		),
	)
	require.NoError(t, setFourEyes())

	got, err := f.backend.Get(f.ctx, "waf.accounts", f.account, f.admin)
	require.NoError(t, err)
	_, err = f.backend.Update(
		f.ctx,
		"waf.accounts",
		f.account,
		got.Record.Version,
		action.Object{
			"name":          jsonMarshal(t, "Renamed"),
			"changeControl": jsonMarshal(t, "fourEyes"),
		},
		f.admin,
		nil,
	)
	require.NoError(t, err)
}
