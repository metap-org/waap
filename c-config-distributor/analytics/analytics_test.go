package analytics

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/metap/pkg/kit/httpx"
)

func client(url, secret string) *Client {
	return New(http.DefaultClient, url+"/", secret, httpx.NewStaticServiceTokenSource("tok"))
}

func TestABatchIsSentWithBothCredentialsAndRejectionsAreCounted(t *testing.T) {
	var path, auth, secret, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, auth, body = r.URL.Path, r.Header.Get("Authorization"), string(raw)
		secret = r.Header.Get(IngestHeader)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"data":{"rejected":[{}]}}`))
	}))
	defer server.Close()

	rejected, err := client(server.URL, "s3cret").
		WriteSecurityEvents(context.Background(), []map[string]any{{"zoneId": "z"}})

	require.NoError(t, err)
	assert.Equal(t, 1, rejected)
	assert.Equal(t, "/v1/security-events/ingest", path)
	assert.Equal(t, "Bearer tok", auth)
	assert.Equal(t, "s3cret", secret)
	assert.JSONEq(t, `{"events":[{"zoneId":"z"}]}`, body)
}

func TestFailuresFailTheWholeBatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	ctx := context.Background()

	_, err := client(server.URL, "").WriteSecurityEvents(ctx, nil)
	assert.ErrorContains(t, err, "returned 502: down")
	_, err = client(server.URL, "").
		WriteSecurityEvents(ctx, []map[string]any{{"bad": make(chan int)}})
	assert.Error(t, err)
	_, err = client("://", "").WriteSecurityEvents(ctx, nil)
	assert.Error(t, err)
	server.Close()
	_, err = client(server.URL, "").WriteSecurityEvents(ctx, nil)
	assert.ErrorContains(t, err, "POST ")
}
