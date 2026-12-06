// Layer: APP · service. What the product looks at on a zone, and the presets it applies: DNS, origin, rules, plan usage.

// Each method reads the zone as the caller (one they cannot read is not theirs to check), does one
// piece of work, and keeps what it learned on the zone through the record service directly: a check's
// result is not an edit a person makes, and clients may not write those fields.

package zone

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/model"
)

// VerifyDNS asks DNS whether the zone's hostname is pointed at the edge, and keeps the answer.
func (s *Service) VerifyDNS(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (netcheck.ZoneDNSCheck, error) {
	// 1. The zone, and a hostname to look up.
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return netcheck.ZoneDNSCheck{}, err
	}
	hostname, _ := jx.AsString(zone.Data[model.FieldHostname])
	if hostname == "" {
		return netcheck.ZoneDNSCheck{}, crud.NewServiceErrorMsg(http.StatusBadRequest, errcode.ValidationFailed, "Zone has no hostname.")
	}
	// 2. What DNS says.
	routed, checked := s.net.CheckRouting(hostname)
	status := model.DNSNotRouted
	if routed {
		status = model.DNSRouted
	}
	// 3. Keep it on the zone.
	updated, err := s.store.save(ctx, who, id, zone.Version, crud.JsonObject{
		model.FieldDNSRoutingStatus: jx.String(status),
		model.FieldLastDNSCheckAt:   jx.String(standard.NowRFC3339()),
	}, nil)
	if err != nil {
		return netcheck.ZoneDNSCheck{}, err
	}
	return netcheck.ZoneDNSCheck{Zone: updated, DNSRouted: routed, Checked: checked}, nil
}

// TestOrigin makes one request to the zone's own origin and keeps whether it answered, so onboarding
// can show how far a person got. A failed save does not hide the answer.
func (s *Service) TestOrigin(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (map[string]any, error) {
	// 1. The zone, and an origin to try.
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return nil, err
	}
	spec := netcheck.OriginSpecOf(zone.Data)
	if spec.Address == "" {
		return nil, crud.NewServiceErrorMsg(http.StatusBadRequest, errcode.ValidationFailed, "Zone has no origin address.")
	}
	if spec.HostHeader == "" {
		spec.HostHeader, _ = jx.AsString(zone.Data[model.FieldHostname])
	}
	// 2. The request.
	answer := s.net.ProbeOrigin(ctx, spec)
	// 3. Keep the result.
	reachable, _ := answer["reachable"].(bool)
	_, err = s.store.save(ctx, who, id, zone.Version, crud.JsonObject{
		model.FieldOriginCheckedAt: jx.String(standard.NowRFC3339()), model.FieldOriginReachable: jx.Bool(reachable),
	}, nil)
	if err != nil {
		slog.Warn("origin check done but not saved on the zone", "zone", id, "error", err)
	}
	return answer, nil
}

// ProbeOrigin tries an origin before any zone exists for it.
func (s *Service) ProbeOrigin(ctx context.Context, in ProbeOriginInput) map[string]any {
	spec := netcheck.OriginSpec{Address: in.OriginAddress, Protocol: in.OriginProtocol, Port: in.OriginPort, HostHeader: in.OriginHostHeader}
	if spec.HostHeader == "" {
		spec.HostHeader = in.Hostname
	}
	return s.net.ProbeOrigin(ctx, spec)
}

// ProbeOriginInput is what the Add zone form sends.
type ProbeOriginInput struct {
	OriginAddress    string `json:"originAddress"`
	OriginProtocol   string `json:"originProtocol"`
	OriginPort       int    `json:"originPort"`
	OriginHostHeader string `json:"originHostHeader"`
	// Hostname is the host header to send when no originHostHeader is given.
	Hostname string `json:"hostname"`
}

// ResolveHostname says what a typed hostname resolves to now.
func (s *Service) ResolveHostname(ctx context.Context, hostname string) (netcheck.HostnameView, error) {
	return s.net.ResolveHostname(ctx, hostname)
}

// ValidatePolicy checks the zone's rules, policies and lists for mistakes. It changes nothing.
func (s *Service) ValidatePolicy(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (any, error) {
	if _, err := s.store.zone(ctx, who, id); err != nil { // the zone exists and the caller may read it
		return nil, err
	}
	return policy.Validate(ctx, s.store.records, id, who)
}

// SyncConfigState recomputes hasConfig from the zone's records.
func (s *Service) SyncConfigState(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (map[string]any, error) {
	// The zone must exist and be readable: the sweep lists by zone id and would say "no config"
	// about a zone that is not there.
	if _, err := s.store.zone(ctx, who, id); err != nil {
		return nil, err
	}
	return policy.SyncConfigState(ctx, s.store.records, who, id)
}

// ExportData is everything configured, as one document.
func (s *Service) ExportData(ctx context.Context, who *permission.RequestContext) (policy.ExportDocument, error) {
	return policy.Export(ctx, s.store.records, who)
}

// PlanUsage is the account's plan, its limits and how much is used.
func (s *Service) PlanUsage(ctx context.Context, who *permission.RequestContext, in policy.UsageIn) (policy.UsageView, error) {
	return policy.Usage(ctx, s.store.records, s.plans, who, in)
}

// ApplyPreset gives the zone a preset's protections. They are written through the guarded backend
// (validation, plan limits, the zone's account, versions), as a person's own edits are, and all in
// one step: the zone gets the whole preset and its single policy version, or nothing.
func (s *Service) ApplyPreset(ctx context.Context, who *permission.RequestContext, id uuid.UUID, preset string) (presets.Result, error) {
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return presets.Result{}, err
	}
	// presets.Apply reads the zone as the caller, so a zone that is missing or unreadable is its error.
	var out presets.Result
	err = unit.Step(ctx, "apply", func(ctx context.Context) error {
		var err error
		out, err = presets.Apply(ctx, s.guarded(), id, preset, who)
		return err
	})
	if err != nil {
		return presets.Result{}, err
	}
	if len(out.Added) > 0 {
		unit.AuditEntry(model.Zones, "zone.preset_applied", id, out)
	}
	return out, unit.Close(ctx)
}
