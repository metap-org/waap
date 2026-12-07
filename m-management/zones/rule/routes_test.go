package rule_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/rule"

	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
)

func TestEveryRouteRefusesStrangers(t *testing.T) {
	app := webtest.New(
		t,
		entities.FirewallRuleEntity(),
		entities.DdosPolicyEntity(),
		entities.IPAccessListEntity(),
	)
	app.Mount(rule.Routes)
	app.AssertProtected()
}
