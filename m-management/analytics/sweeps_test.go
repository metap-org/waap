package analytics_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/metap-org/waap/m-management/analytics"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSweepsKeepTheStatusAnalyticsAnswered(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"later"}}`))
	}))
	t.Cleanup(server.Close)
	_, signer := newSigner(t)
	sweeps := analytics.Sweeps{
		Client: analytics.NewClient(server.URL),
		Tokens: &analytics.ReadTokens{Signer: signer},
		Limit:  1,
	}

	_, err := sweeps.Recent(t.Context(), actiontest.Caller(), nil, time.Now())
	se, ok := action.AsError(err)
	require.True(t, ok, "%v", err)
	assert.EqualValues(t, 503, se.Status)

	_, err = analytics.Sweeps{}.Recent(t.Context(), actiontest.Caller(), nil, time.Now())
	assert.Equal(t, 403, actiontest.Status(err))
}
