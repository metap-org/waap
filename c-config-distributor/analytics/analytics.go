// Package analytics is control-plane's writer into the Analytics plane: edge telemetry goes up
// as batches to analytics-api's ingest endpoint (ADR-0001: telemetry belongs to Analytics, not to
// Management's database).
//
// Auth is the same service-account token this process already holds for Management (the tenant
// the events are filed under is that token's), plus the deployment's ingest secret, so a portal
// user's token alone can't write events. Until per-zone tenant routing exists, every event lands
// in that one service account's tenant — the same behaviour the old Management write path had.
package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/standard"
)

// IngestHeader carries the ingest secret (analytics-plane/api.IngestHeader).
const IngestHeader = "X-Analytics-Ingest-Token"

type Client struct {
	url         string
	requestsURL string
	ingestToken string
	http        *http.Client
	token       *httpx.ServiceTokenSource
}

func New(
	httpClient *http.Client,
	baseURL, ingestToken string,
	token *httpx.ServiceTokenSource,
) *Client {
	base := strings.TrimSuffix(baseURL, "/")
	return &Client{
		url:         base + "/v1/security-events/ingest",
		requestsURL: base + "/v1/zone-requests/ingest",
		ingestToken: ingestToken,
		http:        httpClient,
		token:       token,
	}
}

// WriteSecurityEvents sends one batch. Events the API rejects as invalid are reported back and
// dropped (retrying them can't succeed); a transport or 5xx failure returns an error for the
// whole batch.
func (c *Client) WriteSecurityEvents(
	ctx context.Context,
	events []map[string]any,
) (rejected int, err error) {
	body, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		return 0, err
	}
	raw, err := c.post(ctx, c.url, body)
	if err != nil {
		return 0, err
	}
	var out struct {
		Data struct {
			Rejected []json.RawMessage `json:"rejected"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &out)
	return len(out.Data.Rejected), nil
}

// AddRequests adds each zone's request count to day (ADR-0053, D8). The analytics plane takes the
// batch whole or refuses it whole, so an error means none of it was added.
func (c *Client) AddRequests(ctx context.Context, day time.Time, counts map[string]int64) error {
	if len(counts) == 0 {
		return nil
	}
	type count struct {
		ZoneID   string `json:"zoneId"`
		Day      string `json:"day"`
		Requests int64  `json:"requests"`
	}
	batch := make([]count, 0, len(counts))
	for zone, n := range counts {
		batch = append(batch, count{
			ZoneID:   zone,
			Day:      day.UTC().Format("2006-01-02"),
			Requests: n,
		})
	}
	body, _ := json.Marshal(map[string]any{"counts": batch}) // strings and numbers: cannot fail
	_, err := c.post(ctx, c.requestsURL, body)
	return err
}

// post sends body with both credentials and returns the answer of a 202.
func (c *Client) post(ctx context.Context, url string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
	req.Header.Set(standard.HeaderAuthorization, standard.BearerPrefix+c.token.Current())
	if c.ingestToken != "" {
		req.Header.Set(IngestHeader, c.ingestToken)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusAccepted {
		return nil, fmt.Errorf(
			"POST %s returned %d: %s",
			url,
			resp.StatusCode,
			strings.TrimSpace(string(raw)),
		)
	}
	return raw, nil
}
