package scanning

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatchPostsTheJob(t *testing.T) {
	var path, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(raw)
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)

	status, err := Config{ScannerURL: server.URL}.Scanner().Dispatch(t.Context(), action.Record{})
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "/scans", path)
	assert.Contains(t, body, "callbackPath")
}

func TestNoScannerAndAnUnreachableOne(t *testing.T) {
	t.Setenv("SCANNER_URL", "")
	assert.Nil(t, LoadConfig().Scanner())
	for _, url := range []string{"http://127.0.0.1:1", "://bad"} {
		_, err := Config{ScannerURL: url}.Scanner().Dispatch(t.Context(), action.Record{})
		assert.Error(t, err, url)
	}
}
