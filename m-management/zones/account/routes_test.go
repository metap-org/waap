package account_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/mocks/accountmock"
	"github.com/metap-org/waap/m-management/zones/account"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/stretchr/testify/mock"
)

func TestEveryRouteRefusesStrangers(t *testing.T) {
	app := webtest.New(t, entities.AccountEntity())
	app.Mount(account.Routes(func(*web.State) account.Approvers {
		return accountmock.NewApprovers(t)
	}))
	app.AssertProtected()
}

func TestApproverStatusCallsItsMethod(t *testing.T) {
	app, api := webtest.New(t, entities.AccountEntity()), accountmock.NewAPI(t)
	app.Mount(func(r *web.Router, state *web.State) { account.Mount(r, state, api) })
	id := uuid.New()
	api.EXPECT().
		ApproverStatus(mock.Anything, mock.Anything, id).
		Return(account.ApproverStatus{}, nil)
	app.As("admin").Post("/api/waf.accounts/"+id.String()+"/actions/approverStatus", nil).Want(200)
}
