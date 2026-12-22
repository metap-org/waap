package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/model"
)

// ToRecord renders an event in the generic record envelope the portal reads.
func ToRecord(e Event) action.Record {
	str := func(s string) json.RawMessage { raw, _ := json.Marshal(s); return raw }
	data := action.Object{
		model.FieldZoneID:        str(e.ZoneID),
		model.FieldTriggeredBy:   str(e.TriggeredBy),
		model.FieldTriggeredByID: str(e.TriggeredByID),
		model.FieldAction:        str(e.Action),
		model.FieldSourceIP:      str(e.SourceIP),
		model.FieldRequestPath:   str(e.RequestPath),
		model.FieldOccurredAt:    str(e.OccurredAt.UTC().Format(standard.TimestampMillis)),
	}
	if e.TriggeredByName != "" {
		data[model.FieldTriggeredByName] = str(e.TriggeredByName)
	}
	if e.RayID != "" {
		data[model.FieldRayID] = str(e.RayID)
	}
	if e.Enforced != nil {
		raw, _ := json.Marshal(*e.Enforced)
		data[model.FieldEnforced] = raw
	}
	return action.Record{
		ID:        e.ID,
		Entity:    SecurityEvents,
		Data:      data,
		Version:   1,
		CreatedAt: e.IngestedAt,
		UpdatedAt: e.IngestedAt,
	}
}

// failure maps an Analytics API error onto a ServiceError, keeping its status and code; any
// other error (network, decode) stays a plain internal error.
func failure(err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return action.NewError(uint16(apiErr.Status), apiErr.Code, apiErr.Message)
	}
	return err
}

// Window lists events since a cutoff, newest first, up to limit — what the alerting
// domain's correlation and alert evaluation read. The time bound is pushed to Analytics rather than
// filtered after the fact, so a busy zone can't push in-window events past the limit with
// out-of-window ones.
func (c *Client) Window(
	ctx context.Context,
	token string,
	filters map[string]string,
	since time.Time,
	limit int,
) ([]action.Record, error) {
	page, err := c.List(ctx, token, ListParams{
		Filters: filters,
		Since:   &since,
		Limit:   limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]action.Record, 0, len(page.Records))
	for _, e := range page.Records {
		out = append(out, ToRecord(e))
	}
	return out, nil
}
