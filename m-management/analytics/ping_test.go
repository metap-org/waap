package analytics_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/metap-org/waap/m-management/analytics"
	"github.com/stretchr/testify/assert"
)

// Ping is what metap_dependency_up{name="analytics"} reports: up only on a 200 from /health.
func TestPingSaysWhetherAnalyticsAnswers(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/health", r.URL.Path)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	client := analytics.NewClient(srv.URL + "/")
	assert.NoError(t, client.Ping(t.Context()))
	status = http.StatusServiceUnavailable
	assert.Error(t, client.Ping(t.Context()), "degraded: ClickHouse is away")
	srv.Close()
	assert.Error(t, client.Ping(t.Context()), "not answering")
	assert.Error(t, analytics.NewClient("::bad").Ping(t.Context()))
}
