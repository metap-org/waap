package enforcement_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/enforcementmock"
	"github.com/metap-org/waap/m-management/zones/enforcement"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestRoutes(t *testing.T) {
	app, api := webtest.New(t, entities.ZoneEntity()), enforcementmock.NewAPI(t)
	app.Mount(func(r *web.Router, state *web.State) { enforcement.Mount(r, state, api) })
	app.AssertProtected()

	id := uuid.New()
	api.EXPECT().Readiness(mock.Anything, mock.Anything, id).Return(enforcement.Readiness{}, nil)
	app.As("admin").
		Post("/api/waf.zones/"+id.String()+"/actions/enforcementReadiness", nil).
		Want(200)
	api.EXPECT().
		Enable(mock.Anything, mock.Anything, id, enforcement.EnableInput{Enforce: []string{"r1"}}).
		Return(enforcement.EnableResult{}, nil)
	app.As("admin").
		Post("/api/waf.zones/"+id.String()+"/actions/enableEnforcement", map[string]any{
			"input": map[string]any{"enforce": []string{"r1"}},
		}).
		Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := webtest.New(t, entities.ZoneEntity())
	app.Mount(enforcement.Routes(func(s *web.State) action.Backend { return s.BaseRecords() }, nil))
	assert.True(t, app.State.ActionRouted(model.Zones, model.ActionReadiness))
	assert.True(t, app.State.ActionRouted(model.Zones, model.ActionEnableEnforcement))
}

func TestRoutesTakeTheTrafficTheyAreGiven(t *testing.T) {
	app := webtest.New(t, entities.ZoneEntity())
	asked := false
	app.Mount(enforcement.Routes(
		func(s *web.State) action.Backend { return s.BaseRecords() },
		func(*web.State) enforcement.Traffic { asked = true; return nil },
	))
	assert.True(t, asked)
}
