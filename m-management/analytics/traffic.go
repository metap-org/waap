package analytics

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/waap/model"
)

// ZoneTraffic reads how many requests a zone served (ADR-0053, D8), counted by the edge and kept per
// day by Analytics. The caller's route has already decided they may read the zone; the read token
// names that one zone, so Analytics answers for nothing else.
type ZoneTraffic struct {
	Client *Client
	Tokens *ReadTokens
}

// RequestsSince is zone's total from the day of since on.
func (z ZoneTraffic) RequestsSince(
	ctx context.Context,
	zoneID uuid.UUID,
	since time.Time,
) (int64, error) {
	token, err := z.Tokens.ForScope(scope.All().Limit(model.ScopeZone, zoneID.String()))
	if err != nil {
		return 0, err
	}
	q := url.Values{}
	q.Set("zoneId", zoneID.String())
	q.Set("since", since.UTC().Format("2006-01-02"))
	var out struct {
		Requests int64 `json:"requests"`
	}
	if err := z.Client.do(
		ctx,
		token,
		http.MethodGet,
		"/v1/zone-requests?"+q.Encode(),
		nil,
		&out,
	); err != nil {
		return 0, failure(err)
	}
	return out.Requests, nil
}
