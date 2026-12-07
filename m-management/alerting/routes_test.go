package alerting_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/m-management/alerting/entities"
	"github.com/metap-org/waap/m-management/mocks/alertingmock"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func newApp(t *testing.T) *webtest.App {
	return webtest.New(
		t,
		entities.AlertPolicyEntity(),
		entities.AlertNotificationEntity(),
		entities.IncidentEntity(),
		entities.FalsePositiveEntity(),
	)
}

func TestRoutes(t *testing.T) {
	app, api, any1 := newApp(t), alertingmock.NewAPI(t), mock.Anything
	app.Mount(func(r *web.Router, state *web.State) { alerting.Mount(r, state, api) })
	app.AssertProtected()

	id, admin := uuid.New(), app.As("admin")
	api.EXPECT().Correlate(any1, any1, any1).Return(alerting.Correlation{}, nil)
	api.EXPECT().Evaluate(any1, any1).Return(nil, nil)
	api.EXPECT().Test(any1, any1, id).Return(nil, nil)

	admin.Post("/api/waf.incidents/actions/correlate", nil).Want(200)
	admin.Post("/api/waf.alert_policies/actions/evaluate", nil).Want(200)
	admin.Post("/api/waf.alert_policies/"+id.String()+"/actions/test", nil).Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := newApp(t)
	app.Mount(alerting.Routes(alerting.Config{}))
	assert.True(t, app.State.ActionRouted(model.Incidents, model.ActionCorrelate))
}
