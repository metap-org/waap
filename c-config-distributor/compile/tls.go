package compile

import (
	"log/slog"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/model"
)

// Origin is how the edge reaches the zone's origin (ADR-0056), read from the zone's origin
// settings the way management's origin check reads them (model.ParseOrigin). An address that
// does not parse gives nil: the edge then falls back to originAddress, and management refused
// that address when it was written anyway.
func Origin(zone management.Record) *ruleset.Origin {
	address, _ := zone.Str(model.FieldOriginAddress)
	protocol, _ := zone.Str(model.FieldOriginProtocol)
	port, _ := zone.Int64(model.FieldOriginPort)
	origin, err := model.ParseOrigin(address, protocol, int(port))
	if err != nil {
		slog.Warn("zone origin does not parse: compiled from its address alone",
			"zone_id", zone.ID, "error", err)
		return nil
	}
	hostHeader, _ := zone.Str(model.FieldOriginHostHeader)
	out := &ruleset.Origin{
		Scheme:     origin.Scheme,
		Host:       origin.Host,
		Port:       origin.Port,
		HostHeader: hostHeader,
	}
	if origin.Scheme == model.OriginHTTPS {
		out.TLSMode = ruleset.TLSStrict
		if mode, _ := zone.Str(model.FieldOriginTLSMode); mode == model.OriginTLSNoVerify {
			out.TLSMode = ruleset.TLSNoVerify
		}
	}
	return out
}

// HTTPS is the zone's redirect to https and HSTS policy (ADR-0056); nil when it sets neither. HSTS
// is sent only when the zone has a max-age (0 included: that takes a policy back).
func HTTPS(zone management.Record) *ruleset.HTTPSSettings {
	out := &ruleset.HTTPSSettings{}
	out.Redirect, _ = zone.Bool(model.FieldHTTPSRedirect)
	if raw, ok := zone.Data[model.FieldHSTSMaxAge]; ok && string(raw) != "null" {
		maxAge, _ := zone.Int64(model.FieldHSTSMaxAge)
		subdomains, _ := zone.Bool(model.FieldHSTSIncludeSubdomains)
		preload, _ := zone.Bool(model.FieldHSTSPreload)
		out.HSTS = &ruleset.HSTS{
			MaxAge:            maxAge,
			IncludeSubdomains: subdomains,
			Preload:           preload,
		}
	}
	if !out.Redirect && out.HSTS == nil {
		return nil
	}
	return out
}
