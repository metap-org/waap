package compile

import (
	"encoding/json"
	"log/slog"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/model"
)

// ClientIP is where the edge takes the zone's client address from (ADR-0054): nil for a zone reached
// directly; behind a CDN, the zone's header (else the provider's) and the provider's ranges merged
// with the zone's own. A zone behind a CDN that ends up with no header or no range compiles as
// direct, loudly: management refuses such a zone, so it means the operator emptied a preset.
func ClientIP(zone management.Record, presets map[string]model.CDNPreset) *ruleset.ClientIPSource {
	if source, _ := zone.Str(model.FieldClientIPSource); source != model.ClientIPCDN {
		return nil
	}
	provider, _ := zone.Str(model.FieldCDNProvider)
	preset := presets[provider] // custom and an unknown name have none
	header, _ := zone.Str(model.FieldClientIPHeader)
	if header == "" {
		header = preset.Header
	}
	var own []string
	if raw, ok := zone.Data[model.FieldTrustedRanges]; ok {
		_ = json.Unmarshal(raw, &own) // management checked it is a list of strings
	}
	trusted := make([]string, 0, len(preset.Ranges)+len(own))
	seen := map[string]bool{}
	for _, r := range append(append([]string(nil), preset.Ranges...), own...) {
		if !seen[r] {
			seen[r] = true
			trusted = append(trusted, r)
		}
	}
	if header == "" || len(trusted) == 0 {
		slog.Warn("zone is behind a CDN with no header or no range: compiled as reached directly",
			"zone_id", zone.ID, "provider", provider)
		return nil
	}
	cdnOnly, _ := zone.Bool(model.FieldCDNOnly)
	return &ruleset.ClientIPSource{
		Header:  header,
		Trusted: trusted,
		CDNOnly: cdnOnly,
	}
}
