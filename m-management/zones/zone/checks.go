// Layer: APP · service. What the product looks at on a zone, and the presets it applies: DNS, origin, rules, plan usage.

// Each method reads the zone as the caller (one they cannot read is not theirs to check), does one
// piece of work, and keeps what it learned on the zone through the record service directly: a check's
// result is not an edit a person makes, and clients may not write those fields.

package zone

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/model"
)

// VerifyDNS asks DNS whether the zone's hostname is pointed at the edge, and keeps the answer.
func (s *Service) VerifyDNS(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (netcheck.ZoneDNSCheck, error) {
	// 1. The zone, and a hostname to look up.
	zone, err := s.liveZone(ctx, who, id)
	if err != nil {
		return netcheck.ZoneDNSCheck{}, err
	}
	hostname, _ := jx.AsString(zone.Data[model.FieldHostname])
	if hostname == "" {
		return netcheck.ZoneDNSCheck{}, action.BadRequest("Zone has no hostname.")
	}
	// 2. What DNS says.
	routed, checked := s.net.CheckRouting(hostname)
	status := model.DNSNotRouted
	if routed {
		status = model.DNSRouted
	}
	// 3. Keep it on the zone.
	updated, err := s.store.save(ctx, who, id, zone.Version, action.Object{
		model.FieldDNSRoutingStatus: jx.String(status),
		model.FieldLastDNSCheckAt:   jx.String(standard.NowRFC3339()),
	}, nil)
	if err != nil {
		return netcheck.ZoneDNSCheck{}, err
	}
	return netcheck.ZoneDNSCheck{
		Zone:      updated,
		DNSRouted: routed,
		Checked:   checked,
	}, nil
}

// TestOrigin makes one request to the zone's own origin and keeps whether it answered, so onboarding
// can show how far a person got. A failed save does not hide the answer.
func (s *Service) TestOrigin(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (map[string]any, error) {
	// 1. The zone, and an origin to try.
	zone, err := s.liveZone(ctx, who, id)
	if err != nil {
		return nil, err
	}
	spec := netcheck.OriginSpecOf(zone.Data)
	if spec.Address == "" {
		return nil, action.BadRequest("Zone has no origin address.")
	}
	if spec.HostHeader == "" {
		spec.HostHeader, _ = jx.AsString(zone.Data[model.FieldHostname])
	}
	// 2. The request.
	answer := s.net.ProbeOrigin(ctx, spec)
	// 3. Keep the result.
	reachable, _ := answer["reachable"].(bool)
	_, err = s.store.save(ctx, who, id, zone.Version, action.Object{
		model.FieldOriginCheckedAt: jx.String(
			standard.NowRFC3339(),
		),
		model.FieldOriginReachable: jx.Bool(reachable),
	}, nil)
	if err != nil {
		slog.Warn("origin check done but not saved on the zone", "zone", id, "error", err)
	}
	return answer, nil
}

// ProbeOrigin tries an origin that is not saved yet (the Add zone form).
func (s *Service) ProbeOrigin(
	ctx context.Context,
	_ *permission.RequestContext,
	in ProbeOriginInput,
) (map[string]any, error) {
	spec := netcheck.OriginSpec{
		Address:    in.OriginAddress,
		Protocol:   in.OriginProtocol,
		Port:       in.OriginPort,
		HostHeader: in.OriginHostHeader,
		NoVerify:   in.OriginTLSMode == model.OriginTLSNoVerify,
	}
	if spec.HostHeader == "" {
		spec.HostHeader = in.Hostname
	}
	return s.net.ProbeOrigin(ctx, spec), nil
}

// ProbeOriginInput is an origin as typed into the form.
type ProbeOriginInput struct {
	OriginAddress    string `json:"originAddress"`
	OriginProtocol   string `json:"originProtocol"`
	OriginPort       int    `json:"originPort"`
	OriginHostHeader string `json:"originHostHeader"`
	// OriginTLSMode: noVerify leaves an https origin's certificate unchecked (ADR-0056).
	OriginTLSMode string `json:"originTlsMode"`
	// Hostname is the zone's name, used as the host header when none is given.
	Hostname string `json:"hostname"`
}

// HostnameInput is a hostname as typed.
type HostnameInput struct {
	Hostname string `json:"hostname"`
}

// ResolveHostname says what a typed hostname resolves to now.
func (s *Service) ResolveHostname(
	ctx context.Context,
	_ *permission.RequestContext,
	in HostnameInput,
) (netcheck.HostnameView, error) {
	return s.net.ResolveHostname(ctx, in.Hostname)
}

// CommonRules counts the rules for every zone that apply to this one too, for a caller who may not
// see them.
func (s *Service) CommonRules(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (policy.CommonRules, error) {
	if _, err := s.store.zone(ctx, who, id); err != nil {
		return policy.CommonRules{}, err
	}
	return s.reports.Common(ctx, who)
}

// ValidatePolicy lints the zone's policy.
func (s *Service) ValidatePolicy(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (policy.ValidationReport, error) {
	if _, err := s.store.zone(
		ctx,
		who,
		id,
	); err != nil { // the zone exists and the caller may read it
		return policy.ValidationReport{}, err
	}
	return s.reports.Validate(ctx, id, who)
}

// SyncConfigState recomputes whether the zone has any policy.
func (s *Service) SyncConfigState(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (map[string]any, error) {
	if _, err := s.liveZone(ctx, who, id); err != nil {
		return nil, err
	}
	return s.reports.SyncConfigState(ctx, id, who)
}

// ExportData is the customer's policy as one document.
func (s *Service) ExportData(
	ctx context.Context,
	who *permission.RequestContext,
) (policy.ExportDocument, error) {
	return s.reports.Export(ctx, who)
}

// PlanUsage is what the account uses of its plan.
func (s *Service) PlanUsage(
	ctx context.Context,
	who *permission.RequestContext,
	in policy.UsageIn,
) (policy.UsageView, error) {
	return s.reports.Usage(ctx, who, in)
}

// PresetInput names a preset.
type PresetInput struct {
	Preset string `json:"preset"`
}

// ApplyPreset gives the zone a preset's protections as one unit of work.
func (s *Service) ApplyPreset(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in PresetInput,
) (presets.Result, error) {
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return presets.Result{}, err
	}
	var out presets.Result
	err = unit.Step(ctx, "apply", func(ctx context.Context) error {
		var err error
		out, err = s.presets.Apply(ctx, id, in.Preset, who)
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
