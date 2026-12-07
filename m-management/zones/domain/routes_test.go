package domain_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/domainmock"
	"github.com/metap-org/waap/m-management/zones/domain"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func TestRoutes(t *testing.T) {
	app, api := webtest.New(t, entities.DomainEntity()), domainmock.NewAPI(t)
	app.Mount(func(r *web.Router, state *web.State) { domain.Mount(r, state, api) })
	app.AssertProtected()

	id := uuid.New()
	api.EXPECT().
		Verify(any1, any1, id, domain.VerifyInput{Method: "httpFile"}).
		Return(domain.Verification{}, nil)
	app.As("admin").
		Post("/api/waf.domains/"+id.String()+"/actions/verifyDns", webtest.Input("method", "httpFile")).
		Want(200)
}

func TestRoutesAsMainMountsThem(t *testing.T) {
	app := webtest.New(t, entities.DomainEntity())
	app.Mount(domain.Routes(netcheck.Config{}))
	assert.True(t, app.State.ActionRouted(model.Domains, model.ActionVerifyDNS))
}
