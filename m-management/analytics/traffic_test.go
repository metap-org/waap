package analytics_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAZonesRequestsAreReadWithATokenForThatZone(t *testing.T) {
	srv, reqs, _ := fakeAnalyticsAPI(t)
	key, signer := newSigner(t)
	zone := uuid.New()
	traffic := analytics.ZoneTraffic{
		Client: analytics.NewClient(srv.URL),
		Tokens: &analytics.ReadTokens{Signer: signer, Tenant: uuid.New()},
	}
	got, err := traffic.RequestsSince(
		t.Context(),
		zone,
		time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC),
	)
	require.NoError(t, err)
	assert.EqualValues(t, 12345, got)
	r := (*reqs)[0]
	assert.Equal(t, zone.String(), r.URL.Query().Get("zoneId"))
	assert.Equal(t, "2026-12-15", r.URL.Query().Get("since"))
	claims := readClaims(t, r.Header.Get("Authorization"), key)
	assert.Equal(t, analytics.ZoneAccessLimited, claims["zoneAccess"])
	assert.Equal(t, []any{zone.String()}, claims["zones"])

	// Analytics refuses: its status comes through.
	down := analytics.ZoneTraffic{
		Client: analytics.NewClient(srv.URL + "/nope"),
		Tokens: traffic.Tokens,
	}
	_, err = down.RequestsSince(t.Context(), zone, time.Now())
	assert.Equal(t, http.StatusBadRequest, actiontest.Status(err))
	// No signer: nothing is readable.
	none := analytics.ZoneTraffic{Client: traffic.Client, Tokens: &analytics.ReadTokens{}}
	_, err = none.RequestsSince(t.Context(), zone, time.Now())
	assert.Equal(t, http.StatusForbidden, actiontest.Status(err))
}
