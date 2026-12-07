// Layer: APP · helper. Reading records and their fields.

package alerting

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
)

func jsonStr(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func jsonAsString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func jsonAsInt(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return int64(n), true
}

func strField(record action.Record, field string) string {
	s, _ := jsonAsString(record.Data[field])
	return s
}

// listRecords lists up to limit records with plain equality filters, unwrapping the service
// result into a plain error — every caller here treats a permission/validation failure as "abort
// the sweep", not as an empty set, because silently proceeding on an empty read would create
// nothing and look exactly like "there was nothing to do".
func listRecords(
	ctx context.Context,
	records action.Backend,
	entity string,
	filters [][2]string,
	limit int64,
	rc *permission.RequestContext,
) ([]action.Record, error) {
	result, err := records.List(ctx, entity, query.ListInput{
		Limit:   limit,
		Filters: filters,
	}, rc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", entity, err)
	}
	return result.Data, nil
}
