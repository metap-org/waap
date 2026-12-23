// Layer: APP · service. What a zone may say about TLS (ADR-0056).

package zone

import (
	"fmt"
	"strings"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// tlsFields are the zone's TLS settings, checked together.
var tlsFields = []string{
	model.FieldOriginTLSMode,
	model.FieldOriginTLSNote,
	model.FieldHSTSMaxAge,
	model.FieldHSTSIncludeSubdomains,
	model.FieldHSTSPreload,
}

// namesTLS reports whether data sets any TLS setting.
func namesTLS(data action.Object) bool {
	for _, f := range tlsFields {
		if _, ok := data[f]; ok {
			return true
		}
	}
	return false
}

// checkTLS judges the TLS settings the zone would have after the write: before (the stored zone, nil
// for a new one) with data on top. Leaving the origin unchecked needs a reason; HSTS options need a
// max-age, within two years; preload needs subdomains and at least a year.
func checkTLS(before, data action.Object) error {
	if !namesTLS(data) {
		return nil
	}
	merged := action.Object{}
	for _, f := range tlsFields {
		if v, ok := before[f]; ok {
			merged[f] = v
		}
		if v, ok := data[f]; ok {
			merged[f] = v
		}
	}
	fieldErrors := map[string][]string{}
	mode, _ := jx.AsString(merged[model.FieldOriginTLSMode])
	note, _ := jx.AsString(merged[model.FieldOriginTLSNote])
	if mode == model.OriginTLSNoVerify && strings.TrimSpace(note) == "" {
		fieldErrors[model.FieldOriginTLSNote] = []string{
			"is required: say why the origin's certificate is not checked",
		}
	}
	maxAge, hasMaxAge := jx.AsFloat(merged[model.FieldHSTSMaxAge])
	subdomains, _ := jx.AsBool(merged[model.FieldHSTSIncludeSubdomains])
	preload, _ := jx.AsBool(merged[model.FieldHSTSPreload])
	switch {
	case hasMaxAge && (maxAge < 0 || maxAge > model.HSTSMaxAgeLimit || maxAge != float64(int64(maxAge))):
		fieldErrors[model.FieldHSTSMaxAge] = []string{
			fmt.Sprintf("must be a whole number of seconds from 0 to %d", model.HSTSMaxAgeLimit),
		}
	case !hasMaxAge && (subdomains || preload):
		fieldErrors[model.FieldHSTSMaxAge] = []string{"is required to send HSTS"}
	case preload && (!subdomains || maxAge < model.HSTSPreloadMinMaxAge):
		fieldErrors[model.FieldHSTSPreload] = []string{fmt.Sprintf(
			"needs subdomains included and a max-age of at least %d seconds",
			model.HSTSPreloadMinMaxAge,
		)}
	}
	if len(fieldErrors) > 0 {
		return action.InvalidFields(fieldErrors)
	}
	return nil
}
