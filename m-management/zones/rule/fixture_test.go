package rule_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/metap-org/waap/m-management/mocks/rulemock"
	"github.com/metap-org/waap/m-management/zones/rule"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/mock"
)

const any1 = mock.Anything

// fixture is the rule service with its quota open, one zone in an account, and one rule in it.
type fixture struct {
	action.Backend // as REST reaches the service
	records        *actiontest.Records
	guards         *rulemock.Guards
	history        *rulemock.History
	who            *permission.RequestContext
	zone, rule     uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		guards:  rulemock.NewGuards(t),
		history: rulemock.NewHistory(t),
		who:     actiontest.Caller("admin"),
		zone:    uuid.New(),
		rule:    uuid.New(),
	}
	f.Backend = rule.NewService(rule.Deps{
		Records: f.records,
		Guards:  f.guards,
		History: f.history,
	}).Backend()
	f.records.Store(model.Zones, f.zone, map[string]any{"accountId": "acc"})
	f.records.Store(model.FirewallRules, f.rule, map[string]any{"zoneId": f.zone.String()})
	f.guards.EXPECT().WithinQuota(any1, any1, any1, any1, any1).RunAndReturn(
		func(ctx context.Context, _ string, _ action.Object, _ *permission.RequestContext, write func(context.Context) error) error {
			return write(ctx)
		}).
		Maybe()
	f.history.EXPECT().Baseline(any1, any1, any1).Maybe()
	return f
}

// mode puts the zone's account under change control (or "off").
func (f *fixture) mode(mode string) {
	f.guards.EXPECT().ChangeControl(any1, any1, any1).Return(mode, nil)
}

// recordsVersions expects the writes to be kept in history.
func (f *fixture) recordsVersions() { f.history.EXPECT().Changed(any1, any1, any1, any1, any1) }

func obj(pairs map[string]any) action.Object {
	out := action.Object{}
	for k, v := range pairs {
		out[k], _ = json.Marshal(v)
	}
	return out
}

func in(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func (f *fixture) create(t *testing.T, entity string, data map[string]any) int {
	_, err := f.Create(t.Context(), entity, obj(data), f.who, nil)
	return actiontest.Status(err)
}

func (f *fixture) update(t *testing.T, data map[string]any) int {
	_, err := f.Update(t.Context(), model.FirewallRules, f.rule, 1, obj(data), f.who, nil)
	return actiontest.Status(err)
}

func (f *fixture) delete(t *testing.T) int {
	_, err := f.Delete(t.Context(), model.FirewallRules, f.rule, 1, f.who, nil)
	return actiontest.Status(err)
}
