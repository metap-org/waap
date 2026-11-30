// Layer: APP · wiring. Reads configuration and plugs the app's pieces into metap's app.Options; no business rules.

// management-service is the whole Management plane in one process: the Customer Portal's backend.
// It serves every management entity (zones, scanning, alerting, billing) and the portal talks to it
// directly; there is no gateway in front. Each domain lives in its own package and plugs into
// metap through the same points (docs/architecture/08-cross-cutting/21-metap-vs-app-map.md):
//
//   - zones:    zones, domains, DDoS policies, firewall rules, IP lists, accounts, policy versions
//   - scanning: scan jobs and findings
//   - alerting: alert policies, notifications, incidents, false positives
//   - billing:  plans, subscriptions, plan change requests
//
// This process is also the token issuer (JWKS_KEYS_DIR): it signs every token and publishes
// /.well-known/jwks.json, which analytics-api verifies against. Telemetry (waf.security_events) is a
// read model over the Analytics plane, the one thing here that lives outside this database.
package main

import (
	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/app"
	"github.com/metap-org/metap/pkg/config"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"

	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/migrations"
	"github.com/metap-org/waap/m-management/scanning"
	"github.com/metap-org/waap/m-management/zones"

	// Declared entities register themselves in init(); app.Main reconciles them, referenced first.
	_ "github.com/metap-org/waap/m-management/alerting/entities"
	_ "github.com/metap-org/waap/m-management/billing/entities"
	_ "github.com/metap-org/waap/m-management/scanning/entities"
	_ "github.com/metap-org/waap/m-management/zones/entities"
)

func main() {
	config.MustLoadFileFromEnv() // before any setting is read
	app.Main(options())
}

// options describes the service. `management-service migrate ...` reads it too.
func options() app.Options {
	zonesCfg, billingCfg := zones.LoadConfig(), billing.LoadConfig()
	scanningCfg, alertingCfg := scanning.LoadConfig(), alerting.LoadConfig()

	return app.Options{
		Name: "management-service",
		// waap has no tenants: one database, one constant tenant id (model.SingleTenantID). Customers
		// are accounts. The service never reads control.tenants.
		SingleDatabase: true,
		// Nothing in the database names the tenant any more; a sign-in without one lands here.
		DefaultTenant: uuid.MustParse(model.SingleTenantID),
		// The entity tables come from these files, applied with `management-service migrate up`;
		// the service never creates or alters them when it starts.
		Migrations:    migrations.FS,
		MigrationsDir: "m-management/migrations",
		// Every write to the REST record routes goes through the zones guard chain (it steps aside
		// for entities it has no rule for). Plan limits are asked of the billing domain, in-process.
		WrapBackend: func(state *web.State) (crud.RecordBackend, error) {
			return zones.Guarded(state.Crud, billingCfg.PlanSource(state.Crud), state.Router).WithApprovers(zones.Approvers(state)), nil
		},
		Actions: func(state *web.State, reg *crud.ActionRegistry) error {
			for _, register := range []func(*web.State, *crud.ActionRegistry) error{
				zones.RegisterActions(zonesCfg, billingCfg.PlanSource(state.Crud)),
				scanning.RegisterActions(scanningCfg),
				alerting.RegisterActions(alertingCfg),
				billing.RegisterActions(billingCfg),
			} {
				if err := register(state, reg); err != nil {
					return err
				}
			}
			return nil
		},
		// Only the scanner's callback is a route of its own; everything else is an entity or an action.
		Routes: scanning.MountRoutes,
		// waf.security_events: a read model over the Analytics plane (ClickHouse), served here with
		// a read token signed for the scope the caller may read through, so the portal lists and aggregates it like any entity.
		ExternalEntities: []app.ExternalEntity{{
			Definition: analytics.SecurityEventEntity(),
			Backend: func(state *web.State) (crud.RecordBackend, error) {
				return analytics.NewBackend(analytics.NewClient(alertingCfg.AnalyticsURL), state.TokenSigner, state.Permissions)
			},
		}},
	}
}
