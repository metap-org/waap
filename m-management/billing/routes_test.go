package billing_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/mocks/billingmock"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/billing/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func newApp(t *testing.T) *webtest.App {
	return webtest.New(
		t,
		entities.PlanEntity(),
		entities.SubscriptionEntity(),
		entities.PlanChangeRequestEntity(),
	)
}

func TestRoutes(t *testing.T) {
	app, api, any1 := newApp(t), billingmock.NewAPI(t), mock.Anything
	app.Mount(func(r *web.Router, state *web.State) { billing.Mount(r, state, api) })
	// Any member may ask and list: the service checks that they administer the account.
	app.AssertProtected(
		"POST /api/waf.plan_change_requests/actions/requestPlanChange",
		"POST /api/waf.plan_change_requests/actions/myPlanRequests",
	)

	id, admin := uuid.New(), app.As("admin")
	api.EXPECT().RequestPlanChange(any1, any1, "a", "p", "n").Return(nil, nil)
	api.EXPECT().MyPlanRequests(any1, any1, "a").Return([]map[string]any{}, nil)
	api.EXPECT().DecidePlanChange(any1, any1, id, true, "n", any1).Return(nil, nil)

	base := "/api/waf.plan_change_requests/"
	admin.Post(base+"actions/requestPlanChange", webtest.Input("accountId", "a", "planId", "p", "note", "n")).
		Want(200)
	admin.Post(base+"actions/myPlanRequests", webtest.Input("accountId", "a")).Want(200)
	admin.Post(base+id.String()+"/actions/decide", webtest.Input("approve", true, "note", "n")).
		Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := newApp(t)
	app.Mount(billing.Routes(billing.Config{}))
	assert.True(t, app.State.ActionRouted(model.PlanChanges, model.ActionDecidePlan))
}
