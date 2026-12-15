package scanning

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatchPostsTheJob(t *testing.T) {
	var path, body, auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, body, auth = r.URL.Path, string(raw), r.Header.Get("Authorization")
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)

	cfg := Config{
		ScannerURL:   server.URL,
		ScannerToken: "s3cret",
	}
	status, err := cfg.Scanner().Dispatch(t.Context(), ScanRequest{Target: "shop.example.com"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "/scans", path)
	assert.Equal(t, "Bearer s3cret", auth)
	assert.Contains(t, body, `"target":"shop.example.com"`)
	assert.Contains(t, body, "callbackPath")
}

// A scanner URL with no token sends nothing: the scanner would refuse an unsigned job anyway.
func TestDispatchNeedsTheToken(t *testing.T) {
	_, err := Config{
		ScannerURL: "http://127.0.0.1:1",
	}.Scanner().
		Dispatch(t.Context(), ScanRequest{})
	assert.ErrorIs(t, err, errNoScannerToken)
}

func TestNoScannerAndAnUnreachableOne(t *testing.T) {
	t.Setenv("SCANNER_URL", "")
	assert.Nil(t, LoadConfig().Scanner())
	for _, url := range []string{"http://127.0.0.1:1", "://bad"} {
		cfg := Config{
			ScannerURL:   url,
			ScannerToken: "t",
		}
		_, err := cfg.Scanner().Dispatch(t.Context(), ScanRequest{})
		assert.Error(t, err, url)
	}
}
