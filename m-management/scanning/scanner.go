// Layer: APP · adapter. The scanner backend over HTTP.

package scanning

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/model"
)

type httpScanner struct{ url string }

func (s httpScanner) Dispatch(ctx context.Context, job action.Record) (int, error) {
	body, _ := json.Marshal(map[string]any{
		"scanJobId":       job.ID,
		model.FieldZoneID: job.Data[model.FieldZoneID],
		"scanType":        job.Data[model.FieldScanType],
		"callbackPath":    fmt.Sprintf("/internal/scan-jobs/%s/findings", job.ID),
	})
	// The job is already queued: a caller who goes away must not cancel the hand-off half way.
	req, err := http.NewRequestWithContext(
		context.WithoutCancel(ctx),
		http.MethodPost,
		s.url+"/scans",
		bytes.NewReader(body),
	)
	if err != nil {
		return 0, err
	}
	req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
	resp, err := httpx.NewClient(scannerTimeout).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
