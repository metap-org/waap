package rule

import (
	"testing"

	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/stretchr/testify/assert"
)

// Every endpoint of the three entities sits behind a sign-in, and each has the same six.
func TestEveryRuleEndpointNeedsASignIn(t *testing.T) {
	r := router.New()
	Routes(func(*web.State) billing.PlanLookup { return nil })(r, &web.State{})
	assert.Empty(t, web.RoutesWithoutOneAccessRule(r))

	got := map[string]bool{}
	for _, route := range r.Routes() {
		assert.Equal(t, []string{"authenticated"}, route.Labels, route.Pattern)
		got[route.Pattern] = true
	}
	for _, entity := range Entities {
		for _, p := range []string{
			"GET /api/" + entity, "GET /api/" + entity + "/{id}", "POST /api/" + entity + "/aggregate",
			"POST /api/" + entity, "PATCH /api/" + entity + "/{id}", "DELETE /api/" + entity + "/{id}",
		} {
			assert.True(t, got[p], "missing route: %s", p)
		}
	}
}
