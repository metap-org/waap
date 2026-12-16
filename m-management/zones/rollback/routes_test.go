package rollback_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/rollbackmock"
	"github.com/metap-org/waap/m-management/zones/rollback"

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
	app, api := webtest.New(
		t,
		entities.PolicyVersionEntity(),
		entities.ConfigVersionEntity(),
	), rollbackmock.NewAPI(
		t,
	)
	app.Mount(func(r *web.Router, state *web.State) { rollback.Mount(r, state, api) })
	app.AssertProtected()

	id := uuid.New()
	api.EXPECT().Rollback(mock.Anything, mock.Anything, id).Return(rollback.Result{}, nil)
	app.As("admin").Post("/api/waf.config_versions/"+id.String()+"/actions/rollback", nil).Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := webtest.New(t, entities.PolicyVersionEntity(), entities.ConfigVersionEntity())
	app.Mount(rollback.Routes(func(s *web.State) action.Backend { return s.BaseRecords() }))
	assert.True(t, app.State.ActionRouted(model.ConfigVersions, model.ActionRollback))
}
