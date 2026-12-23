// Layer: APP · service. What a zone may say about the CDN in front of it (ADR-0054).

package zone

import (
	"encoding/json"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// clientIPFields are the zone's client IP settings, checked together.
var clientIPFields = []string{
	model.FieldClientIPSource,
	model.FieldCDNProvider,
	model.FieldClientIPHeader,
	model.FieldTrustedRanges,
	model.FieldCDNOnly,
}

// namesClientIP reports whether data sets any client IP setting.
func namesClientIP(data action.Object) bool {
	for _, f := range clientIPFields {
		if _, ok := data[f]; ok {
			return true
		}
	}
	return false
}

// checkClientIP judges the client IP settings the zone would have after the write: before (the
// stored zone, nil for a new one) with data on top. A header and ranges, when given, must be
// acceptable whatever the source; a zone behind a CDN needs a provider, a header (its own or the
// provider's) and at least one range (the provider's or its own).
func (s *Service) checkClientIP(before, data action.Object) error {
	if !namesClientIP(data) {
		return nil
	}
	merged := action.Object{}
	for _, f := range clientIPFields {
		if v, ok := before[f]; ok {
			merged[f] = v
		}
		if v, ok := data[f]; ok {
			merged[f] = v
		}
	}
	fieldErrors := map[string][]string{}
	header, _ := jx.AsString(merged[model.FieldClientIPHeader])
	if header != "" {
		if problem := rules.CheckClientIPHeader(header); problem != "" {
			fieldErrors[model.FieldClientIPHeader] = []string{problem}
		}
	}
	ranges, ok := stringList(merged[model.FieldTrustedRanges])
	if !ok {
		fieldErrors[model.FieldTrustedRanges] = []string{
			"must be a list of addresses or CIDR ranges",
		}
	} else if problems := rules.CheckTrustedRanges(ranges); len(problems) > 0 {
		fieldErrors[model.FieldTrustedRanges] = problems
	}
	if source, _ := jx.AsString(merged[model.FieldClientIPSource]); source == model.ClientIPCDN {
		s.checkBehindCDN(merged, header, ranges, fieldErrors)
	}
	if len(fieldErrors) > 0 {
		return action.InvalidFields(fieldErrors)
	}
	return nil
}

// checkBehindCDN adds what a zone behind a CDN still lacks.
func (s *Service) checkBehindCDN(
	merged action.Object,
	header string,
	ranges []string,
	fieldErrors map[string][]string,
) {
	provider, _ := jx.AsString(merged[model.FieldCDNProvider])
	if provider == "" {
		fieldErrors[model.FieldCDNProvider] = []string{"is required behind a CDN"}
		return
	}
	var preset model.CDNPreset
	if provider != model.CDNCustom && s.cdn != nil {
		preset, _ = s.cdn.CDNPreset(provider)
	}
	if header == "" && preset.Header == "" {
		fieldErrors[model.FieldClientIPHeader] = []string{
			"is required: this CDN has no header configured",
		}
	}
	if len(ranges) == 0 && len(preset.Ranges) == 0 {
		fieldErrors[model.FieldTrustedRanges] = []string{
			"is required: this CDN has no ranges configured by the operator",
		}
	}
}

// stringList reads a JSON list of strings; absent or null is an empty list.
func stringList(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var out []string
	return out, json.Unmarshal(raw, &out) == nil
}
