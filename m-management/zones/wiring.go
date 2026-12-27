// Layer: APP · wiring.

// Package zones puts the zones domain together: its configuration and the guarded record backend
// built from its modules (one folder each). No business rules live here.
package zones

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/account"
	"github.com/metap-org/waap/m-management/zones/cdn"
	"github.com/metap-org/waap/m-management/zones/domain"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/rule"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/m-management/zones/zonegroup"
	"github.com/metap-org/waap/model"
)

// Config is everything the zones domain reads from its environment: what the outbound checks need.
// It is read once, in cmd/, and passed down; nothing below main calls env.*
// (docs/architecture/08-cross-cutting/20-code-structure-standard.md, 2.10).
type Config = netcheck.Config

// LoadConfig reads the settings: the environment, then the config file (CONFIG_FILE), then the default.
func LoadConfig() Config {
	return Config{
		DoHURL:              env.String("DOH_RESOLVER_URL", "https://dns.google/resolve"),
		EdgeCNAMETarget:     env.String("EDGE_CNAME_TARGET", "edge.waf.local"),
		AllowPrivateTargets: env.String("ALLOW_PRIVATE_TARGETS", "") == "true",
		EdgeEgressAddresses: env.List("EDGE_EGRESS_ADDRESSES"),
		EdgeEgressChangedAt: env.String("EDGE_EGRESS_CHANGED_AT", ""),
	}
}

// LoadCDNPresets reads the operator's CDN presets (ADR-0054) from CDN_PRESETS_FILE; unset: none,
// and a zone behind a CDN declares its own ranges.
func LoadCDNPresets() (cdn.Presets, error) {
	return cdn.Load(env.String("CDN_PRESETS_FILE", ""))
}

// Guarded is the backend every write in this process goes through: each entity by the service that
// writes it (packages zone, rule, domain, account), a change request by nobody (only its actions).
// The one place it is built. plans may be nil (no limits); locks is what serialises the plan-limit
// count-then-create (the tenant router in production, nil for the in-process default).
// cdn are the operator's CDN presets a zone is checked against (nil: none).
func Guarded(
	inner action.Backend,
	plans model.PlanLookup,
	locks guard.Locker,
	cdn model.CDNPresetLookup,
) *guard.Backend {
	return GuardedWith(inner, Options{
		Plans: plans,
		Locks: locks,
		CDN:   cdn,
	})
}

// Options are what the guarded backend is built from besides the records.
type Options struct {
	Plans model.PlanLookup // nil: no limits
	Locks guard.Locker     // nil: in this process only
	CDN   model.CDNPresetLookup
	// Approvers counts who could approve, for switching an account to four-eyes (nil: not checked).
	Approvers guard.ApproverCounter
	// Zone groups (ADR-0059): who may put a zone in one (nil: nobody), the roles a deleted group
	// takes with it, and the unit of work both go in. A backend without the last two deletes no
	// group.
	Permissions *permission.PermissionService
	Roles       zonegroup.RoleRevoker
	Sink        action.Sink
}

// GuardedWith is Guarded with everything the REST routes need.
func GuardedWith(inner action.Backend, o Options) *guard.Backend {
	groups := guard.Groups{
		Records:     inner,
		Permissions: o.Permissions,
		Locks:       o.Locks,
	}
	b := guard.New(inner).
		WithEntity(model.Zones, zone.NewService(zone.Deps{
			Records: inner,
			Guards: guard.ZoneChecks{
				Records: inner,
				Plans:   o.Plans,
				Locks:   o.Locks,
			},
			Groups: groups,
			CDN:    o.CDN,
		}).Backend()).
		WithEntity(model.Domains, domain.NewService(domain.Deps{
			Records: inner,
			Guards:  guard.DomainChecks{Records: inner},
		}).Backend()).
		WithEntity(model.Accounts, account.NewService(inner, o.Approvers).Backend()).
		WithEntity(model.ZoneGroups, zonegroup.NewService(zonegroup.Deps{
			Records: inner,
			Groups:  groups,
			Roles:   o.Roles,
			Sink:    o.Sink,
		}).Backend())
	rules := rule.NewService(rule.Deps{
		Records: inner,
		Guards: guard.RuleChecks{
			Records: inner,
			Plans:   o.Plans,
			Locks:   o.Locks,
		},
		History: versions.History{Records: inner},
	}).Backend()
	for _, entity := range rule.Entities {
		b = b.WithEntity(entity, rules)
	}
	return b
}
