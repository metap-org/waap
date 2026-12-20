// Layer: APP · service. The alerting domain's operations beyond a record's own CRUD.

// The alerting domain's operations beyond generic CRUD.
//
// Two of the things the product spec lists as needing real code live here, and both for the
// same reason: they are decisions over a SET of records, not a read or write of one record, so
// no metadata-driven CRUD route can generate them.
//
//   - the action waf.incidents.correlate (correlate.go): turns recent SecurityEvents into Incidents
//     using the static v1 rule: same zoneId + same sourceIp inside a 15-minute window, threshold
//     events or more. Static, not per-tenant configurable.
//   - the action waf.alert_policies.evaluate (evaluate.go): the AlertPolicy side: "N events in M
//     minutes on the same zone" (counted per zone, never summed across zones), producing an
//     AlertNotification per firing.
//
// SecurityEvents live in the Analytics plane (ClickHouse), not here: both sweeps read them through
// its query API with a system-wide read token signed for the run (ANALYTICS_URL), with the time
// window pushed into the query. Retention is ClickHouse's table TTL.
//
// Both are actions rather than background loops so a schedule can drive them while a portal
// user/operator can also trigger one on demand.
package alerting

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zoneaccount"
	"github.com/metap-org/waap/model"
)

// Service runs the alerting actions.
type Service struct {
	// Records is the service's own backend: these actions read and write records as the system's own
	// bookkeeping, checked against the caller's permissions by the record service.
	Records     action.Backend
	Sink        action.Sink
	Events      Events
	Sender      Sender
	Permissions *permission.PermissionService
}

// NewService is the service as the process runs it.
func NewService(state *web.State, cfg Config) Service {
	cfg.Mail = state.Mailer
	return Service{
		// Incidents the correlation opens take their zone's account, as one created over REST does.
		Records:     zoneaccount.New(state.BaseRecords(), model.Incidents),
		Sink:        state.Sink(),
		Permissions: state.Permissions,
		Events:      cfg.events(state.TokenSigner),
		Sender:      cfg,
	}
}
