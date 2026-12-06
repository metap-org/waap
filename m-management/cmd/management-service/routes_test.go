package main

import (
	"testing"

	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

// The API of this service, as one list: every entity's records are routed in this service's own
// code, behind a sign-in. Only waf.security_events (a read model served from the analytics plane)
// is metap's.
func TestEveryEntityHasItsRecordsRouted(t *testing.T) {
	r := router.New()
	options().Routes(r, &web.State{})
	assert.Empty(t, web.RoutesWithoutOneAccessRule(r))

	got := map[string]bool{}
	for _, route := range r.Routes() {
		got[route.Pattern] = true
	}
	for _, entity := range []string{
		model.Accounts, model.Domains, model.Zones, model.DdosPolicies, model.FirewallRules, model.IPAccessLists,
		model.PolicyVersions, model.ChangeRequests,
		model.ScanJobs, model.ScanFindings,
		model.AlertPolicies, model.AlertNotifications, model.Incidents, model.FalsePositives,
		model.Plans, model.Subscriptions, model.PlanChanges,
	} {
		for _, pattern := range []string{
			"GET /api/" + entity, "GET /api/" + entity + "/{id}", "POST /api/" + entity + "/aggregate",
			"POST /api/" + entity, "PATCH /api/" + entity + "/{id}", "DELETE /api/" + entity + "/{id}",
		} {
			assert.True(t, got[pattern], "not routed in this service: %s", pattern)
		}
	}
}
