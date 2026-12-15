package scan

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// management answers each callback with the next status in statuses (the last one repeats).
func management(
	t *testing.T,
	statuses ...int,
) (*httptest.Server, *atomic.Int32, *http.Request, *[]byte) {
	t.Helper()
	var calls atomic.Int32
	var last http.Request
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		last = *r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(statuses[min(n, len(statuses))-1])
		_, _ = w.Write([]byte(`{"error":{}}`))
	}))
	t.Cleanup(server.Close)
	return server, &calls, &last, &body
}

func callback(base string) Callback {
	return Callback{
		Base:     base,
		APIKey:   "mk_test",
		Client:   http.DefaultClient,
		Attempts: 3,
		Backoff:  time.Millisecond,
	}
}

func TestTheCallbackPostsTheBatchAsTheServiceAccount(t *testing.T) {
	server, calls, last, body := management(t, http.StatusOK)
	yes := true
	require.NoError(t, callback(server.URL).Report(t.Context(), job(jobID), Batch{Succeeded: &yes}))
	assert.EqualValues(t, 1, calls.Load())
	assert.Equal(t, "/internal/scan-jobs/"+jobID+"/findings", last.URL.Path)
	assert.Equal(t, "Bearer mk_test", last.Header.Get("Authorization"))
	var sent map[string]any
	require.NoError(t, json.Unmarshal(*body, &sent))
	assert.Equal(t, []any{}, sent["findings"], "never null")
	assert.Equal(t, true, sent["succeeded"])
}

func TestTheCallbackRetriesOnlyWhatMayGetThrough(t *testing.T) {
	server, calls, _, _ := management(t, http.StatusBadGateway, http.StatusOK)
	require.NoError(t, callback(server.URL).Report(t.Context(), job(jobID), Batch{}))
	assert.EqualValues(t, 2, calls.Load(), "a 5xx is retried")

	server, calls, _, _ = management(t, http.StatusConflict)
	err := callback(server.URL).Report(t.Context(), job(jobID), Batch{})
	assert.ErrorContains(t, err, "409")
	assert.EqualValues(t, 1, calls.Load(), "a 4xx is not")

	server, calls, _, _ = management(t, http.StatusInternalServerError)
	err = callback(server.URL).Report(t.Context(), job(jobID), Batch{})
	assert.ErrorContains(t, err, "500")
	assert.EqualValues(t, 3, calls.Load(), "and gives up after Attempts")
}

func TestTheCallbackStopsWhenItsContextEnds(t *testing.T) {
	server, calls, _, _ := management(t, http.StatusServiceUnavailable)
	c := callback(server.URL)
	c.Backoff = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for calls.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	assert.Error(t, c.Report(ctx, job(jobID), Batch{}))
}

func TestTheCallbackWithNoManagement(t *testing.T) {
	assert.Error(t, callback("http://127.0.0.1:1").Report(t.Context(), job(jobID), Batch{}))
	assert.Error(t, callback("://bad").Report(t.Context(), job(jobID), Batch{}))
}
