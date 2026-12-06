// Layer: APP · service. Field checks on what a person typed about a zone.

package zone

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// hostnameOf reports the hostname a zone payload names. Without one, a create is left to the record
// service's own "required field" error.
func hostnameOf(data crud.JsonObject) (string, bool) { return jx.AsString(data[model.FieldHostname]) }

// normalizeFields cleans what a person typed into a zone's own fields before they are stored:
// the hostname to its canonical form, and tags to a short list of distinct labels. The origin port
// must be a real port. Fields absent from data stay absent (an update touches only what it names).
func normalizeFields(data crud.JsonObject) (crud.JsonObject, error) {
	out := jx.Clone(data)
	fieldErrors := map[string][]string{}
	if raw, ok := jx.AsString(data[model.FieldHostname]); ok {
		h, err := rules.NormalizeHostname(raw)
		if err != nil {
			fieldErrors[model.FieldHostname] = []string{err.Error()}
		} else {
			out[model.FieldHostname] = jx.String(h)
		}
	}
	if port, ok := jx.AsFloat(data[model.FieldOriginPort]); ok && (port < 1 || port > 65535 || port != float64(int(port))) {
		fieldErrors[model.FieldOriginPort] = []string{"must be a port between 1 and 65535"}
	}
	if raw, ok := data[model.FieldTags]; ok && string(raw) != "null" {
		tags, err := normalizeTags(raw)
		if err != nil {
			fieldErrors[model.FieldTags] = []string{err.Error()}
		} else {
			out[model.FieldTags] = tags
		}
	}
	if len(fieldErrors) > 0 {
		return nil, crud.NewServiceErrorFields(422, errcode.ValidationFailed, fieldErrors)
	}
	return out, nil
}

const (
	maxTags      = 10
	maxTagLength = 32
)

// normalizeTags accepts a JSON array of strings and returns it trimmed, de-duplicated (ignoring
// case) and bounded: a tag is a short label, not free text.
func normalizeTags(raw json.RawMessage) (json.RawMessage, error) {
	var in []string
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("must be a list of text labels")
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		if len([]rune(t)) > maxTagLength {
			return nil, fmt.Errorf("a tag is at most %d characters", maxTagLength)
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(out) > maxTags {
		return nil, fmt.Errorf("at most %d tags", maxTags)
	}
	b, _ := json.Marshal(out)
	return b, nil
}
