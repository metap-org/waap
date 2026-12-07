// Package sync turns a change into a published rule-set — the shared middle both entry points
// use.
//
// Two paths reach here and they must not drift, which is why they share one function:
//   - subscribe (incremental): an outbox event says something about zone X changed.
//   - resync (periodic): sweep every zone, whatever has or hasn't been heard about.
//
// The incremental path is an OPTIMISATION. Convergence is guaranteed by the sweep, because an
// event can always be missed: a message dead-letters, a replica dies mid-handle, someone edits
// the database directly. Anything that only worked because an event arrived would be a latent
// outage.
package sync

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/metap-org/waap/c-config-distributor/ports"

	"github.com/metap-org/waap/c-config-distributor/compile"
	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/model"
)

// Zone recompiles and republishes one zone by id, or unpublishes it if it has gone away or is no
// longer in a servable state. Idempotent — running it twice against unchanged input writes the
// same bytes, which is what makes the periodic sweep safe to run every minute.
//
// knownHostname is the hostname this zone was last published under, when the caller knows it. It
// matters for the delete case: once the record is gone there is nothing left to read a hostname
// from, so without it the stale rule-set would sit in Redis — still protecting (or still
// exposing) that hostname — until the next full resync noticed.
func Zone(
	ctx context.Context,
	dp ports.ConfigSource,
	distributor ports.RuleSink,
	zoneID, tenantID string,
	knownHostname *string,
) error {
	zone, err := dp.Zone(ctx, zoneID)
	if err != nil {
		return err
	}
	if zone == nil {
		if knownHostname != nil {
			return distributor.Unpublish(ctx, *knownHostname)
		}
		slog.Debug(
			"zone deleted and no known hostname — leaving it to the next resync",
			"zone_id",
			zoneID,
		)
		return nil
	}

	hostname, hasHostname := zone.Str(model.FieldHostname)
	if !compile.Publishable(*zone) {
		if hasHostname {
			return distributor.Unpublish(ctx, hostname)
		}
		if knownHostname != nil {
			return distributor.Unpublish(ctx, *knownHostname)
		}
		return nil
	}

	global, err := ReadGlobal(ctx, dp)
	if err != nil {
		return err
	}
	compiled, ok, err := Compile(ctx, dp, *zone, tenantID, global)
	if err != nil {
		return err
	}
	if !ok {
		slog.Warn("zone could not be compiled (missing hostname?), skipping", "zone_id", zoneID)
		return nil
	}

	// A hostname rename leaves the rule-set under the old key, which would keep the old hostname
	// protected by a config nobody can see in the portal any more.
	if knownHostname != nil && *knownHostname != compiled.Hostname {
		if err := distributor.Unpublish(ctx, *knownHostname); err != nil {
			return err
		}
	}

	return distributor.Publish(ctx, compiled)
}

// Global is what applies to every zone: rules and IP access lists with no zoneId.
type Global struct {
	Rules       []management.Record
	AccessLists []management.Record
}

// ReadGlobal fetches it. The sweep reads it once for all zones.
func ReadGlobal(ctx context.Context, dp ports.ConfigSource) (Global, error) {
	rules, err := dp.GlobalRulesFor(ctx)
	if err != nil {
		return Global{}, err
	}
	accessLists, err := dp.GlobalIPAccessListsFor(ctx)
	if err != nil {
		return Global{}, err
	}
	return Global{
		Rules:       rules,
		AccessLists: accessLists,
	}, nil
}

// Compile reads what belongs to one zone and compiles it together with the global entries. Both
// paths go through here, so they cannot publish different rule-sets for the same input. ok is false
// when the zone cannot be compiled.
func Compile(
	ctx context.Context,
	dp ports.ConfigSource,
	zone management.Record,
	tenantID string,
	global Global,
) (compiled ruleset.CompiledZone, ok bool, err error) {
	ddosPolicies, err := dp.DdosPoliciesFor(ctx, zone.ID)
	if err != nil {
		return compiled, false, err
	}
	rules, err := dp.RulesFor(ctx, zone.ID)
	if err != nil {
		return compiled, false, err
	}
	accessLists, err := dp.IPAccessListsFor(ctx, zone.ID)
	if err != nil {
		return compiled, false, err
	}
	compiled, ok = compile.CompileZone(
		zone,
		tenantID,
		ddosPolicies,
		append(rules, global.Rules...),
		append(accessLists, global.AccessLists...),
	)
	return compiled, ok, nil
}

// ZoneIDFromEvent resolves which zone a change event is about. A waf.zones event names the zone
// directly; a policy/rule/access-list event names its own record, whose zoneId is the zone to
// recompile. Returns ("", false) for a waf.firewall_rules or waf.ip_access_lists event whose
// zoneId is JSON null too — a global ("global") create/update/delete has no single zone to
// resolve to, so the caller falls through to its existing "let the next resync pick it up" path
// for exactly the same reason it does for a delete event. This is an accepted v1 trade-off, not
// an oversight: a global change takes effect within one resync interval instead of
// immediately, rather than building a "fan this event out to every zone in the tenant" path for
// the incremental route.
func ZoneIDFromEvent(entity string, payload json.RawMessage) (string, bool) {
	var envelope struct {
		RecordID *string                    `json:"recordId"`
		Data     map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return "", false
	}
	switch entity {
	case model.Zones:
		if envelope.RecordID != nil {
			return *envelope.RecordID, true
		}
		return "", false
	case model.DdosPolicies, model.FirewallRules, model.IPAccessLists:
		raw, ok := envelope.Data[model.FieldZoneID]
		if !ok {
			return "", false
		}
		var zoneID string
		// JSON null (a global entry) unmarshals into "" without an error.
		if err := json.Unmarshal(raw, &zoneID); err != nil || zoneID == "" {
			return "", false
		}
		return zoneID, true
	default:
		return "", false
	}
}

// HostnameFromEvent returns the hostname carried in a waf.zones event's payload, when there is
// one. A delete event has no data at all, which is exactly why Zone also accepts the hostname
// from the caller's own index.
func HostnameFromEvent(payload json.RawMessage) (string, bool) {
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return "", false
	}
	raw, ok := envelope.Data[model.FieldHostname]
	if !ok {
		return "", false
	}
	var hostname string
	if err := json.Unmarshal(raw, &hostname); err != nil {
		return "", false
	}
	return hostname, true
}
