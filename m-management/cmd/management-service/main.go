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
	"context"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/m-management/zones/cdn"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/app"
	"github.com/metap-org/metap/pkg/auth/identity"
	"github.com/metap-org/metap/pkg/config"
	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"

	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/migrations"
	"github.com/metap-org/waap/m-management/requestdata"
	"github.com/metap-org/waap/m-management/scanning"
	"github.com/metap-org/waap/m-management/sweep"
	"github.com/metap-org/waap/m-management/zoneaccount"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/account"
	"github.com/metap-org/waap/m-management/zones/approvers"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/configversion"
	"github.com/metap-org/waap/m-management/zones/domain"
	"github.com/metap-org/waap/m-management/zones/enforcement"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/onboarding"
	"github.com/metap-org/waap/m-management/zones/rollback"
	"github.com/metap-org/waap/m-management/zones/rule"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/m-management/zones/zonegroup"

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
	// The CDN providers' headers and ranges (ADR-0054): a file that does not check out stops the
	// start, since a wrong range would let anybody choose their address.
	cdnPresets, err := zones.LoadCDNPresets()
	if err != nil {
		slog.Error("loading the CDN presets", standard.LogError, err)
		os.Exit(1)
	}

	return app.Options{
		Name: "management-service",
		// waap has no tenants: one database, one constant tenant id (model.SingleTenantID). Customers
		// are accounts. The service never reads meta_tenants.
		SingleDatabase: true,
		// Nothing in the database names the tenant any more; a sign-in without one lands here.
		DefaultTenant: uuid.MustParse(model.SingleTenantID),
		// What metap_dependency_up reports besides the database (METRICS_DATABASE_SECONDS): the
		// Analytics plane, which events, alerts and readiness read from.
		Dependencies: func(*web.State) (map[string]func(context.Context) error, error) {
			return map[string]func(context.Context) error{
				"analytics": analytics.NewClient(alertingCfg.AnalyticsURL).Ping,
			}, nil
		},
		// The entity tables come from these files, applied with `management-service migrate up`;
		// the service never creates or alters them when it starts.
		Migrations:    migrations.FS,
		MigrationsDir: "m-management/migrations",
		// A role on a zone group is that role on each zone in it now (ADR-0059): worked out on every
		// request, before anything is checked.
		ScopedRoles: func(
			ctx context.Context,
			state *web.State,
			tenant uuid.UUID,
			assigned []permission.ScopedRole,
		) ([]permission.ScopedRole, error) {
			return zonegroup.Roles{Router: state.Router}.Effective(ctx, tenant, assigned)
		},
		// An account's admins manage who holds a role on its zone groups and zones too.
		ScopeParent: func(
			ctx context.Context,
			state *web.State,
			tenant uuid.UUID,
			scope permission.ScopeRef,
		) (permission.ScopeRef, error) {
			return zonegroup.Roles{Router: state.Router}.Parent(ctx, tenant, scope)
		},
		// A customer sees the people of their own accounts, never another customer's.
		PeopleScopes: func(
			ctx context.Context,
			state *web.State,
			rc *permission.RequestContext,
		) ([]permission.ScopeRef, error) {
			return zonegroup.Roles{Router: state.Router}.InAccountsOf(ctx, rc)
		},
		// Every write to the REST record routes goes through zones.Guarded: waf.zones by its service
		// (zones/zone), the rest through the guard chain. Plan limits are asked of the billing domain, in-process.
		WrapBackend: func(state *web.State) (action.Backend, error) {
			return zones.GuardedWith(state.BaseRecords(), zones.Options{
					Plans:       billingCfg.PlanSource(state.BaseRecords()),
					Locks:       state.Locks(),
					CDN:         cdnPresets,
					Approvers:   approvers.From(state),
					Permissions: state.Permissions,
					Roles:       zonegroup.Roles{Router: state.Router},
					Sink:        state.Sink(),
				}).
					WithEntity(model.ScanJobs, zoneaccount.New(state.BaseRecords(), model.ScanJobs)).

					// What a visitor's request carried is hidden from callers without the right (UC-09).
					WithEntity(model.Incidents, requestdata.New(
						zoneaccount.New(state.BaseRecords(), model.Incidents),
						state.BaseRecords(),
						state.Permissions,
					)).
					WithEntity(model.FalsePositives, requestdata.New(
						state.BaseRecords(),
						state.BaseRecords(),
						state.Permissions,
					)).
					WithEntity(model.ConfigVersions, configversion.New(
						state.BaseRecords(),
						state.Locks(),
						env.Int("CONFIG_VERSIONS_KEPT", configversion.DefaultKeep),
					)),
				nil
		},
		// Every entity's records are routed here, domain by domain (each package's routes.go), and the scanner's
		// callback, and every declared action. What metap still serves from its generic /api/{entity} routes:
		// a record's audit events (except where requestdata hides them), workflow events and attachments.
		Routes: func(r *web.Router, state *web.State) {
			plans := func(s *web.State) model.PlanLookup {
				return billingCfg.PlanSource(s.BaseRecords())
			}
			guarded := func(s *web.State) *guard.Backend {
				return zones.Guarded(s.Crud, plans(s), s.Router, cdnPresets)
			}
			zone.Routes(zonesCfg, cdnPresets, plans, guarded)(r, state)
			cdn.Routes(cdnPresets)(r, state)
			rule.Routes(r, state)
			zonegroup.Routes(r, state)
			domain.Routes(zonesCfg)(r, state)
			account.Routes(
				func(s *web.State) account.Approvers { return approvers.From(s) },
			)(
				r,
				state,
			)
			changes.Routes(func(s *web.State) action.Backend { return guarded(s) })(r, state)
			rollback.Routes(func(s *web.State) action.Backend { return guarded(s) })(r, state)
			enforcement.Routes(
				func(s *web.State) action.Backend { return guarded(s) },
				// How many requests a zone served, counted by the edge (D8).
				func(s *web.State) enforcement.Traffic {
					return analytics.ZoneTraffic{
						Client: analytics.NewClient(alertingCfg.AnalyticsURL),
						Tokens: &analytics.ReadTokens{
							Signer: s.TokenSigner,
							Tenant: uuid.MustParse(model.SingleTenantID),
						},
					}
				},
			)(r, state)
			scanning.Routes(scanningCfg)(r, state)
			alerting.Routes(alertingCfg)(r, state)
			billing.Routes(billingCfg)(r, state)
			// The history of records with request data, hidden like the records themselves.
			requestdata.AuditRoutes(
				func(s *web.State) action.Backend { return s.BaseRecords() },
			)(
				r,
				state,
			)
		},
		// The passes the system makes on its own: incidents from recent events, alerts, scheduled
		// scans. SWEEP_INTERVAL_SECONDS (default 60, 0 = off) sets how often.
		Configure: func(state *web.State) error {
			every := time.Duration(env.Int("SWEEP_INTERVAL_SECONDS", 60)) * time.Second
			if every <= 0 {
				return nil
			}
			alerts := alerting.NewService(state, alertingCfg)
			scans := scanningCfg.Service(state)
			removed := zone.NewService(zone.Deps{
				Records: state.BaseRecords(),
				Sink:    state.Sink(),
				Roles:   zonegroup.Roles{Router: state.Router},
			})
			// Zones left pending: reminded on days 1, 3, 7, removed at 14 unverified (UC-28).
			reminders := onboarding.Service{
				Records: state.BaseRecords(),
				Zones:   removed,
				Mail:    state.Mailer,
				Emails: onboarding.MemberEmails{
					DB: func(ctx context.Context) (identity.DBTX, error) {
						return state.Router.IdentityPool(ctx, uuid.MustParse(model.SingleTenantID))
					},
					Tenant: uuid.MustParse(model.SingleTenantID),
				},
				PortalURL: state.PublicAppURL,
			}
			// Accounts under four-eyes left with fewer than two approvers: marked, the rest told weekly.
			approverWatch := account.Watch{
				Records:   state.BaseRecords(),
				Approvers: approvers.From(state),
				Mail:      state.Mailer,
				Emails:    reminders.Emails,
				PortalURL: state.PublicAppURL,
			}
			go sweep.Run(context.Background(), every, state.Router,
				sweep.Task{
					Name: "correlate incidents",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := alerts.Correlate(ctx, rc, alerting.CorrelateInput{})
						return err
					},
				},
				sweep.Task{
					Name: "evaluate alert policies",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := alerts.Evaluate(ctx, rc)
						return err
					},
				},
				sweep.Task{
					Name: "onboarding reminders",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := reminders.Run(ctx, rc, time.Now().UTC())
						return err
					},
				},
				sweep.Task{
					Name: "four-eyes approvers",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := approverWatch.Run(ctx, rc, time.Now().UTC())
						return err
					},
				},
				sweep.Task{
					Name: "purge removed zones",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := removed.PurgeRemoved(ctx, rc, time.Now().UTC())
						return err
					},
				},
				sweep.Task{
					Name: "start scheduled scans",
					Run: func(ctx context.Context, rc *permission.RequestContext) error {
						_, err := scans.RunDue(ctx, rc, time.Now().UTC())
						return err
					},
				},
			)
			return nil
		},
		// waf.security_events: a read model over the Analytics plane (ClickHouse), served here with
		// a read token signed for the scope the caller may read through, so the portal lists and aggregates it like any entity.
		ExternalEntities: []app.ExternalEntity{{
			Definition: analytics.SecurityEventEntity(),
			Backend: func(state *web.State) (action.Backend, error) {
				events, err := analytics.NewBackend(
					analytics.NewClient(alertingCfg.AnalyticsURL),
					state.TokenSigner,
					state.Permissions,
				)
				if err != nil {
					return nil, err
				}
				return requestdata.New(
					// A role held inside an account reads the events of the account's zones.
					zoneaccount.NewByZone(events, state.BaseRecords()),
					state.BaseRecords(),
					state.Permissions,
				), nil
			},
		}},
	}
}
