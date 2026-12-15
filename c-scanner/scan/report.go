package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// MaxBatch is the most findings management takes in one callback.
const MaxBatch = 500

// Batch is one callback body. More says further batches follow; the last one completes the job
// (or fails it, with Succeeded false).
type Batch struct {
	Findings  []Finding `json:"findings"`
	Succeeded *bool     `json:"succeeded,omitempty"`
	More      bool      `json:"more,omitempty"`
}

// Reporter posts a batch of one job's results.
type Reporter interface {
	Report(ctx context.Context, job Job, batch Batch) error
}

// Callback posts to management, as the member whose API key it holds (a service account allowed
// to read and run scan jobs and create and update findings).
type Callback struct {
	Base   string // management's URL
	APIKey string // "mk_..."
	Client *http.Client
	// Attempts and Backoff: a batch that does not get through (network, 5xx) is sent again, up to
	// Attempts times, Backoff apart, doubling. A 4xx is not retried: management said no.
	Attempts int
	Backoff  time.Duration
}

var _ Reporter = Callback{}

// errRejected is a 4xx: retrying cannot help.
type errRejected struct {
	status int
	body   string
}

func (e errRejected) Error() string {
	return fmt.Sprintf("management refused the results (%d): %s", e.status, e.body)
}

// Report posts the batch to job.CallbackPath.
func (c Callback) Report(ctx context.Context, job Job, batch Batch) error {
	if batch.Findings == nil {
		batch.Findings = []Finding{}
	}
	body, _ := json.Marshal(batch) // plain strings and bools: cannot fail
	wait := c.Backoff
	for attempt := 1; ; attempt++ {
		err := c.post(ctx, job.CallbackPath, body)
		var rejected errRejected
		if err == nil || attempt >= c.Attempts || errors.As(err, &rejected) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait *= 2
	}
}

func (c Callback) post(ctx context.Context, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
	req.Header.Set(standard.HeaderAuthorization, standard.BearerPrefix+c.APIKey)
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode < 500 {
		return errRejected{
			status: resp.StatusCode,
			body:   string(text),
		}
	}
	return fmt.Errorf("management answered %d: %s", resp.StatusCode, text)
}
