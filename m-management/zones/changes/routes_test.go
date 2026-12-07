package changes_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/changesmock"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/stretchr/testify/mock"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func TestRoutes(t *testing.T) {
	app, api := webtest.New(
		t,
		entities.ChangeRequestEntity(),
		entities.ZoneEntity(),
	), changesmock.NewAPI(
		t,
	)
	app.Mount(func(r *web.Router, state *web.State) { changes.Mount(r, state, api) })
	app.AssertProtected()

	id, admin := uuid.New(), app.As("admin")
	api.EXPECT().
		Propose(mock.Anything, mock.Anything, id, mock.Anything).
		Return(changes.Outcome{}, nil)
	api.EXPECT().
		ProposeGlobal(mock.Anything, mock.Anything, mock.Anything).
		Return(changes.Outcome{}, nil)
	api.EXPECT().
		Revise(mock.Anything, mock.Anything, id, mock.Anything).
		Return(changes.Outcome{}, nil)
	api.EXPECT().Submit(mock.Anything, mock.Anything, id).Return(changes.Outcome{}, nil)
	api.EXPECT().
		Approve(mock.Anything, mock.Anything, id, changes.DecideInput{Comment: "ok"}).
		Return(changes.Outcome{}, nil)
	api.EXPECT().
		Reject(mock.Anything, mock.Anything, id, mock.Anything).
		Return(changes.Status{}, nil)
	api.EXPECT().Cancel(mock.Anything, mock.Anything, id).Return(changes.Status{}, nil)

	admin.Post("/api/waf.zones/"+id.String()+"/actions/createChangeRequest", nil).Want(200)
	admin.Post("/api/waf.change_requests/actions/createGlobalChangeRequest", nil).Want(200)
	base := "/api/waf.change_requests/" + id.String() + "/actions/"
	admin.Post(base+"revise", nil).Want(200)
	admin.Post(base+"submit", nil).Want(200)
	admin.Post(base+"approve", webtest.Input("comment", "ok")).Want(200)
	admin.Post(base+"reject", nil).Want(200)
	admin.Post(base+"cancel", nil).Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := webtest.New(t, entities.ChangeRequestEntity(), entities.ZoneEntity())
	app.Mount(changes.Routes(func(*web.State) action.Backend { return app.Records }))
	assert.True(t, app.State.ActionRouted(model.ChangeRequests, model.ActionApproveChange))
}
