//go:build integration

package zones_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *changeFixture) zoneNow() action.Record {
	f.t.Helper()
	got, err := f.backend.Get(f.ctx, "waf.zones", f.zone.ID, f.admin)
	require.NoError(f.t, err)
	return got.Record
}

// activate puts the fixture's zone in front of traffic; the proof of ownership is written the way
// verification writes it, under the guards.
func (f *changeFixture) activate() {
	f.t.Helper()
	_, err := f.state.Crud.Update(f.ctx, "waf.zones", f.zone.ID, f.zoneNow().Version, action.Object{
		"verificationStatus": jsonMarshal(f.t, "verified"), "hasConfig": json.RawMessage("true"),
	}, f.admin, nil)
	require.NoError(f.t, err)
	_, err = f.backend.Transition(
		f.ctx,
		"waf.zones",
		f.zone.ID,
		"activate",
		f.zoneNow().Version,
		nil,
		f.admin,
		nil,
	)
	require.NoError(f.t, err)
}

func (f *changeFixture) underAttack(
	name string,
	rc *permission.RequestContext,
	input any,
) (*time.Time, error) {
	f.t.Helper()
	var in struct {
		Hours int `json:"hours"`
	}
	if input != nil {
		require.NoError(f.t, json.Unmarshal(jsonMarshal(f.t, input), &in))
	}
	service := zone.NewService(zone.Deps{
		Records: f.state.Crud,
		Editors: zone.RuleEditors{Permissions: f.state.Permissions},
		Sink:    action.NewSink(f.state.Router),
	})
	var view zone.UnderAttackView
	var err error
	if name == "enableUnderAttack" {
		view, err = service.EnableUnderAttack(f.ctx, rc, f.zone.ID, in.Hours)
	} else {
		view, err = service.DisableUnderAttack(f.ctx, rc, f.zone.ID)
	}
	return view.Until, err
}

// storedUntil is the end time as a client, the compiler included, reads it back.
func (f *changeFixture) storedUntil() *time.Time {
	f.t.Helper()
	raw, ok := f.zoneNow().Data["underAttackUntil"]
	if !ok || string(raw) == "null" {
		return nil
	}
	until, err := time.Parse(time.RFC3339, jsonString0(raw))
	require.NoError(f.t, err)
	return &until
}

func TestUnderAttackModeIsAnEmergencySwitchThatEndsByItself(t *testing.T) {
	f := newChangeFixture(t)
	_, err := f.underAttack("enableUnderAttack", f.admin, nil)
	assert.Equal(t, "zone_not_active", code(t, err), "the edge protects active zones only")
	f.activate()
	// Even where every other policy change needs a second person (BR-6).
	f.control("fourEyes")

	until, err := f.underAttack("enableUnderAttack", f.admin, nil)
	require.NoError(t, err)
	assert.WithinDuration(
		t,
		time.Now().Add(2*time.Hour),
		*until,
		time.Minute,
		"two hours unless asked otherwise",
	)
	assert.WithinDuration(t, *until, *f.storedUntil(), time.Second)

	longer, err := f.underAttack("enableUnderAttack", f.admin, map[string]any{"hours": 72})
	require.NoError(t, err, "switching it on again moves the end")
	assert.WithinDuration(t, time.Now().Add(72*time.Hour), *longer, time.Minute)
	for _, hours := range []int{-1, 73} {
		_, err = f.underAttack("enableUnderAttack", f.admin, map[string]any{"hours": hours})
		assert.Equal(t, "validation_failed", code(t, err), "%d", hours)
	}

	off, err := f.underAttack("disableUnderAttack", f.admin, nil)
	require.NoError(t, err)
	assert.Nil(t, off)
	assert.Nil(t, f.storedUntil())
	version := f.zoneNow().Version
	_, err = f.underAttack("disableUnderAttack", f.admin, nil)
	require.NoError(t, err, "off already")
	assert.Equal(t, version, f.zoneNow().Version, "nothing was written")
}

func TestOnlyTheActionsWriteUnderAttackUntil(t *testing.T) {
	f := newChangeFixture(t)
	f.activate()
	later := jsonMarshal(t, time.Now().Add(1000*time.Hour).UTC().Format(time.RFC3339))
	update := func(data action.Object) error {
		_, err := f.backend.Update(
			f.ctx,
			"waf.zones",
			f.zone.ID,
			f.zoneNow().Version,
			data,
			f.admin,
			nil,
		)
		return err
	}
	assert.Equal(t, "validation_failed", code(t, update(action.Object{"underAttackUntil": later})))
	apex := freshApex(t)
	_, err := f.backend.Create(f.ctx, "waf.zones", action.Object{
		"hostname": jsonMarshal(t, "other."+apex), "originAddress": jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"), "underAttackUntil": later,
	}, f.admin, nil)
	assert.Equal(t, "validation_failed", code(t, err))

	_, err = f.underAttack("enableUnderAttack", f.admin, nil)
	require.NoError(t, err)
	assert.Equal(
		t,
		"validation_failed",
		code(t, update(action.Object{"underAttackUntil": json.RawMessage("null")})),
	)
	// A form saves the record back as it read it.
	require.NoError(
		t,
		update(
			action.Object{
				"underAttackUntil": f.zoneNow().Data["underAttackUntil"],
				"tags":             jsonMarshal(t, []string{"web"}),
			},
		),
	)
	assert.NotNil(t, f.storedUntil())
}

// Who may change the zone's firewall rules may switch the mode, and nobody else: through a
// system-wide role, or a role in the zone's own account. The right to edit the zone is not needed.
func TestUnderAttackModeFollowsTheRightToChangeTheZonesRules(t *testing.T) {
	f := newChangeFixture(t)
	f.activate()
	tenant := uuid.MustParse(f.admin.TenantID)
	read := []permission.RoleActionGrant{
		{Role: "security_analyst", HasRole: true, Action: "read"},
		{Role: "viewer", HasRole: true, Action: "read"},
	}
	rules := append(
		[]permission.RoleActionGrant{{Role: "security_analyst", HasRole: true, Action: "update"}},
		read...)
	for entity, grants := range map[string][]permission.RoleActionGrant{"waf.zones": read, "waf.firewall_rules": rules} {
		_, err := f.state.Permissions.SyncBasicPolicies(f.ctx, tenant, entity, grants, nil)
		require.NoError(t, err)
	}
	caller := func(roles []string, scoped ...permission.ScopedRole) *permission.RequestContext {
		return &permission.RequestContext{
			TenantID:    f.admin.TenantID,
			UserID:      uuid.NewString(),
			Roles:       roles,
			HasRoles:    true,
			ScopedRoles: scoped,
		}
	}
	inAccount := func(id uuid.UUID) permission.ScopedRole {
		return permission.ScopedRole{
			Role:      "security_analyst",
			ScopeType: "account",
			ScopeID:   id.String(),
		}
	}

	_, err := f.underAttack("enableUnderAttack", caller([]string{"viewer"}), nil)
	assert.Equal(t, "forbidden", code(t, err))
	_, err = f.underAttack(
		"enableUnderAttack",
		caller([]string{"viewer"}, inAccount(uuid.New())),
		nil,
	)
	assert.Equal(
		t,
		"forbidden",
		code(t, err),
		"an analyst of another account reads this zone but may not change its rules",
	)
	assert.Nil(t, f.storedUntil())

	_, err = f.underAttack(
		"enableUnderAttack",
		caller([]string{"viewer"}, inAccount(f.account)),
		nil,
	)
	require.NoError(t, err, "an analyst of the zone's account")
	_, err = f.underAttack("disableUnderAttack", caller([]string{"viewer"}), nil)
	assert.Equal(t, "forbidden", code(t, err))
	_, err = f.underAttack("disableUnderAttack", caller([]string{"security_analyst"}), nil)
	require.NoError(t, err, "a system-wide analyst")
}

// A change waiting for approval is not made stale by the emergency switch.
func TestUnderAttackModeLeavesAPendingZoneChangeApprovable(t *testing.T) {
	f := newChangeFixture(t)
	f.activate()
	f.control("review")
	draft, err := f.propose(
		f.admin,
		map[string]any{
			"op":     "update",
			"entity": "waf.zones",
			"id":     f.zone.ID.String(),
			"data":   map[string]any{"protectionMode": "enforce"},
		},
	)
	require.NoError(t, err)
	require.True(t, draft.Check.OK, "%+v %+v", draft.Check, draft.Check.Error)
	_, err = f.act("submit", draft.ID, f.admin, nil)
	require.NoError(t, err)

	_, err = f.underAttack("enableUnderAttack", f.admin, nil)
	require.NoError(t, err)
	_, err = f.act("approve", draft.ID, f.admin, nil)
	require.NoError(t, err)
	assert.Equal(t, "enforce", jsonString0(f.zoneNow().Data["protectionMode"]))
	assert.NotNil(t, f.storedUntil())
}
