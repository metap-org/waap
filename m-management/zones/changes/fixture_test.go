package changes

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const any1 = mock.Anything

// fixture is a zone under review with one rule, an author who may write rules and an approver.
// The sink rolls the records back, as the database does when a check is undone.
type fixture struct {
	Service
	records             *actiontest.Records
	sink                *actiontest.Sink
	policies            *permissiontest.Store
	locks               *actiontest.Locker
	author, approver    *permission.RequestContext
	account, zone, rule uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records:  &actiontest.Records{},
		policies: &permissiontest.Store{},
		locks:    &actiontest.Locker{},
		author:   actiontest.Caller("analyst"),
		approver: actiontest.Caller("admin"),
		account:  uuid.New(),
		zone:     uuid.New(),
		rule:     uuid.New(),
	}
	f.approver.TenantID = f.author.TenantID
	f.sink = &actiontest.Sink{Records: f.records}
	for _, entity := range []string{model.FirewallRules, model.IPAccessLists, model.Zones} {
		f.policies.Allow("analyst", entity, "create", "update", "delete")
	}
	f.Service = Service{
		Records:     f.records,
		Policy:      f.records,
		Locks:       f.locks,
		Sink:        f.sink,
		Permissions: permission.NewPermissionService(f.policies),
	}
	f.mode(model.ChangeControlReview)
	f.records.Store(
		model.Zones,
		f.zone,
		map[string]any{"accountId": f.account.String(), "originAddress": "a"},
	)
	f.records.Store(model.FirewallRules, f.rule, f.validRule("old"))
	return f
}

func (f *fixture) validRule(name string) map[string]any {
	return map[string]any{
		"zoneId":         f.zone.String(),
		"name":           name,
		"enabled":        true,
		"priority":       1,
		"ruleType":       "waf",
		"action":         "block",
		"matchCondition": map[string]any{"field": "uri.path", "op": "eq", "value": "/x"},
	}
}

func (f *fixture) mode(mode string) {
	f.records.Store(model.Accounts, f.account, map[string]any{"changeControl": mode})
}

func obj(pairs map[string]any) action.Object {
	out := action.Object{}
	for k, v := range pairs {
		out[k], _ = json.Marshal(v)
	}
	return out
}

// rename is the usual change: the zone's rule gets another name.
func (f *fixture) rename() []Operation {
	return []Operation{
		{
			Op:     OpUpdate,
			Entity: model.FirewallRules,
			ID:     f.rule.String(),
			Data:   obj(map[string]any{"name": "new"}),
		},
	}
}

func (f *fixture) propose(t *testing.T, ops []Operation) (Outcome, error) {
	return f.Propose(t.Context(), f.author, f.zone, ProposeInput{
		Title:      "t",
		Operations: ops,
	})
}

// draft proposes ops and returns the change request's id.
func (f *fixture) draft(t *testing.T, ops []Operation) uuid.UUID {
	out, err := f.propose(t, ops)
	require.NoError(t, err)
	return uuid.MustParse(out.ID)
}

// pending is a change waiting for its approval.
func (f *fixture) pending(t *testing.T) uuid.UUID {
	id := f.draft(t, f.rename())
	_, err := f.Submit(t.Context(), f.author, id)
	require.NoError(t, err)
	return id
}

// field reads one string field of a stored record.
func (f *fixture) field(id uuid.UUID, name string) string {
	var s string
	_ = json.Unmarshal(f.records.Stored[id].Data[name], &s)
	return s
}
