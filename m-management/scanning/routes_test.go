package scanning_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/kit/httpx/router"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/mocks/scanningmock"
	"github.com/metap-org/waap/m-management/scanning"
	"github.com/metap-org/waap/m-management/scanning/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestRoutes(t *testing.T) {
	app, api, any1 := webtest.New(
		t,
		entities.ScanJobEntity(),
		entities.ScanFindingEntity(),
	), scanningmock.NewAPI(
		t,
	), mock.Anything
	app.Mount(func(r *web.Router, state *web.State) { scanning.Mount(r, state, api) })
	id := uuid.New()
	api.EXPECT().SubmitFindings(any1, any1, any1, any1).Return(scanning.Submitted{}, nil)
	// The callback is open to any signed-in caller: the job's own permissions decide.
	app.AssertProtected("POST /internal/scan-jobs/{id}/findings")

	api.EXPECT().Run(any1, any1, id).Return(scanning.ScanRun{}, nil)
	admin := app.As("admin")
	admin.Post("/api/waf.scan_jobs/"+id.String()+"/actions/run", nil).Want(200)
	admin.Post("/internal/scan-jobs/"+id.String()+"/findings", `{"findings":[]}`).Want(200)
	admin.Post("/internal/scan-jobs/"+id.String()+"/findings", `{`).Want(400)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := webtest.New(t, entities.ScanJobEntity(), entities.ScanFindingEntity())
	app.Mount(scanning.Routes(scanning.Config{}))
	assert.True(t, app.State.ActionRouted(model.ScanJobs, model.ActionRun))
}

// A route written by hand is not covered by metap's own route inventory: nothing resolves its caller
// unless it was registered through an access gate. This is that inventory for this module's routes.
func TestRoutesHaveAnAccessRule(t *testing.T) {
	r := router.New()
	scanning.Routes(scanning.Config{})(r, &web.State{})
	assert.NotEmpty(t, r.Routes())
	assert.Empty(t, web.RoutesWithoutOneAccessRule(r))
}
