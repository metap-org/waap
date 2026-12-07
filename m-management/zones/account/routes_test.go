package account_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/account"

	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
)

func TestEveryRouteRefusesStrangers(t *testing.T) {
	app := webtest.New(t, entities.AccountEntity())
	app.Mount(account.Routes)
	app.AssertProtected()
}
