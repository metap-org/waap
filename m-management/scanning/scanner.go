// Layer: APP · adapter. The scanner backend over HTTP.

package scanning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/standard"
)

// errNoScannerToken: SCANNER_URL is set and SCANNER_TOKEN is not.
var errNoScannerToken = errors.New("SCANNER_TOKEN is not set")

// httpScanner hands a job to c-scanner over HTTP, signed with the shared SCANNER_TOKEN.
type httpScanner struct {
	url   string
	token string
}

func (s httpScanner) Dispatch(ctx context.Context, scan ScanRequest) (int, error) {
	if s.token == "" {
		return 0, errNoScannerToken
	}
	body, _ := json.Marshal(scan)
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
	req.Header.Set(standard.HeaderAuthorization, standard.BearerPrefix+s.token)
	resp, err := httpx.NewClient(scannerTimeout).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
