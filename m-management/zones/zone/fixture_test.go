package zone_test

import (
	"context"
	"testing"

	"github.com/metap-org/waap/m-management/mocks/zonemock"
	"github.com/metap-org/waap/m-management/zones/zone"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// any1 stands for an argument a test does not care about.
const any1 = mock.Anything

// fixture is the zone service with its records in memory, every other module mocked, and one active
// zone.
type fixture struct {
	*zone.Service
	records *actiontest.Records
	sink    *actiontest.Sink
	guards  *zonemock.Guards
	net     *zonemock.Network
	reports *zonemock.Reports
	presets *zonemock.Presets
	editors *editors
	groups  *zonemock.Groups
	// revoked are the scopes whose roles were taken away.
	revoked revoked
	who     *permission.RequestContext
	id      uuid.UUID
}

type revoked struct {
	scopes []string
	err    error
}

var _ zone.RoleRevoker = (*revoked)(nil)

func (r *revoked) RevokeOn(
	_ context.Context,
	_ *permission.RequestContext,
	scopeType string,
	id uuid.UUID,
) error {
	r.scopes = append(r.scopes, scopeType+" "+id.String())
	return r.err
}

type editors struct {
	allowed bool
	err     error
	// creates answers MayCreateZoneIn (transfer); refused for every account when false.
	creates bool
}

func (e *editors) MayCreateZoneIn(
	context.Context,
	uuid.UUID,
	*permission.RequestContext,
) (bool, error) {
	return e.creates, e.err
}

func (e *editors) MayEditRules(
	context.Context,
	uuid.UUID,
	action.Object,
	*permission.RequestContext,
) (bool, error) {
	return e.allowed, e.err
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		sink:    &actiontest.Sink{},
		editors: &editors{allowed: true, creates: true},
		guards:  zonemock.NewGuards(t),
		groups:  zonemock.NewGroups(t),
		net:     zonemock.NewNetwork(t),
		reports: zonemock.NewReports(t),
		presets: zonemock.NewPresets(t),
		who:     actiontest.Caller("admin"),
		id:      uuid.New(),
	}
	f.Service = zone.NewService(zone.Deps{
		Records:  f.records,
		Sink:     f.sink,
		Editors:  f.editors,
		Creators: f.editors,
		Guards:   f.guards,
		Groups:   f.groups,
		Roles:    &f.revoked,
		Net:      f.net,
		Reports:  f.reports,
		Presets:  f.presets,
	})
	f.store(
		map[string]any{
			"hostname":      "shop.example.com",
			"status":        "active",
			"originAddress": "203.0.113.7",
		},
	)
	return f
}

// store replaces the zone under test.
func (f *fixture) store(fields map[string]any) { f.records.Store(model.Zones, f.id, fields) }

// quotaAllows lets a create through the plan limit.
func (f *fixture) quotaAllows() {
	f.guards.EXPECT().WithinQuota(any1, any1, any1, any1).RunAndReturn(
		func(ctx context.Context, _ action.Object, _ *permission.RequestContext, write func(context.Context) error) error {
			return write(ctx)
		})
}

func wantStatus(t *testing.T, status int, err error) {
	t.Helper()
	assert.Equal(t, status, actiontest.Status(err), "%v", err)
}

func fields(pairs map[string]any) action.Object {
	records := &actiontest.Records{}
	id := uuid.New()
	records.Store(model.Zones, id, pairs)
	return records.Stored[id].Data
}
