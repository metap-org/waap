package zone

import (
	"testing"

	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

// The endpoints of waf.zones: every one behind a sign-in, and every declared action listed.
func TestEveryZoneEndpointIsListedAndNeedsASignIn(t *testing.T) {
	r := router.New()
	Routes(
		netcheck.Config{},
		func(*web.State) billing.PlanLookup { return nil },
		func(*web.State) *guard.Backend { return nil },
	)(
		r,
		&web.State{},
	)
	assert.Empty(t, web.RoutesWithoutOneAccessRule(r))

	got := map[string]bool{}
	for _, route := range r.Routes() {
		assert.Equal(t, []string{"authenticated"}, route.Labels, route.Pattern)
		got[route.Pattern] = true
	}
	for _, a := range entities.ZoneEntity().Actions {
		if a.Name == model.ActionCreateChange {
			continue // routed by package changes, with the rest of the change requests
		}
		path := "POST /api/waf.zones/actions/" + a.Name
		if a.Scope == "record" {
			path = "POST /api/waf.zones/{id}/actions/" + a.Name
		}
		assert.True(t, got[path], "declared action without a route: %s", path)
	}
}
