package scan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func post(h http.Handler, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/scans", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func body(j Job) string {
	b, _ := json.Marshal(j)
	return string(b)
}

func TestTheScansEndpoint(t *testing.T) {
	started := make(chan string, 10)
	pool := NewPool(runner(blocking(started, nil), &recorder{}), 1, 1)
	ctx, stop := context.WithCancel(t.Context())
	defer func() { stop(); pool.Wait() }()
	pool.Start(ctx)
	h := Handler("s3cret", pool)

	assert.Equal(t, http.StatusUnauthorized, post(h, "", body(job(id(1)))).Code)
	assert.Equal(t, http.StatusUnauthorized, post(h, "wrong", body(job(id(1)))).Code)
	assert.Equal(t, http.StatusBadRequest, post(h, "s3cret", "{").Code)
	bad := job(id(1))
	bad.Target = "10.0.0.1"
	assert.Equal(t, http.StatusBadRequest, post(h, "s3cret", body(bad)).Code)

	assert.Equal(t, http.StatusAccepted, post(h, "s3cret", body(job(id(1)))).Code)
	<-started
	assert.Equal(t, http.StatusConflict, post(h, "s3cret", body(job(id(1)))).Code)
	assert.Equal(t, http.StatusAccepted, post(h, "s3cret", body(job(id(2)))).Code)
	assert.Equal(t, http.StatusServiceUnavailable, post(h, "s3cret", body(job(id(3)))).Code)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))
	assert.Equal(t, http.StatusOK, w.Code)
}

// No token configured: every job is refused, never accepted unsigned.
func TestNoTokenNoJobs(t *testing.T) {
	h := Handler("", NewPool(Runner{}, 1, 1))
	assert.Equal(t, http.StatusUnauthorized, post(h, "", body(job(id(1)))).Code)
}
