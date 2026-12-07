package zone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actionmock"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// The checks that keep what they learned on the zone, against a mocked record service.

func dohCNAME(t *testing.T, target string) netcheck.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Answer":[{"data":"` + target + `."}]}`))
	}))
	t.Cleanup(srv.Close)
	return netcheck.Config{
		DoHURL:          srv.URL,
		EdgeCNAMETarget: "edge.waf.local",
	}
}

func zoneWith(t *testing.T, inner *actionmock.Backend, id uuid.UUID, fields map[string]any) {
	t.Helper()
	inner.EXPECT().Get(mock.Anything, model.Zones, id, mock.Anything).
		Return(action.GetResult{Record: action.Record{
			ID:      id,
			Version: 3,
			Data:    obj(t, fields),
		}}, nil)
}

func TestVerifyDNSKeepsWhetherTheHostnameRoutesToTheEdge(t *testing.T) {
	for _, c := range []struct {
		name, answer, status string
		routed               bool
	}{
		{"points at the edge", "shop.edge.waf.local", model.DNSRouted, true},
		{"points elsewhere", "other.example.net", model.DNSNotRouted, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			inner := actionmock.NewBackend(t)
			id := uuid.New()
			zoneWith(t, inner, id, map[string]any{"hostname": "shop.example.com"})
			inner.EXPECT().
				Update(mock.Anything, model.Zones, id, int32(3), mock.MatchedBy(func(d action.Object) bool {
					_, checked := d[model.FieldLastDNSCheckAt]
					return string(d[model.FieldDNSRoutingStatus]) == `"`+c.status+`"` && checked
				}), mock.Anything, (*string)(nil)).
				Return(action.Record{ID: id}, nil)

			got, err := NewService(Deps{
				Records: inner,
				Net:     dohCNAME(t, c.answer),
			}).VerifyDNS(context.Background(), testRC(), id)
			require.NoError(t, err)
			assert.Equal(t, c.routed, got.DNSRouted)
		})
	}
}

func TestVerifyDNSRefusesAZoneWithoutAHostname(t *testing.T) {
	inner := actionmock.NewBackend(t)
	id := uuid.New()
	zoneWith(t, inner, id, map[string]any{"originAddress": "1.2.3.4"})

	_, err := NewService(Deps{Records: inner}).VerifyDNS(context.Background(), testRC(), id)
	se, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, http.StatusBadRequest, se.Status)
}

func originServer(t *testing.T, hostHeader string) string {
	t.Helper()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hostHeader != "" {
			assert.Equal(
				t,
				hostHeader,
				r.Host,
				"the zone's hostname is the host header when none is set",
			)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	return strings.TrimPrefix(origin.URL, "http://")
}

func TestTestOriginKeepsTheAnswerOnTheZone(t *testing.T) {
	inner := actionmock.NewBackend(t)
	id := uuid.New()
	zoneWith(
		t,
		inner,
		id,
		map[string]any{
			"hostname":       "shop.example.com",
			"originAddress":  originServer(t, "shop.example.com"),
			"originProtocol": "http",
		},
	)
	inner.EXPECT().
		Update(mock.Anything, model.Zones, id, int32(3), mock.MatchedBy(func(d action.Object) bool {
			_, checked := d[model.FieldOriginCheckedAt]
			return string(d[model.FieldOriginReachable]) == "true" && checked
		}), mock.Anything, (*string)(nil)).
		Return(action.Record{ID: id}, nil)

	got, err := NewService(Deps{
		Records: inner,
		Net:     netcheck.Config{AllowPrivateTargets: true},
	}).TestOrigin(context.Background(), testRC(), id)
	require.NoError(t, err)
	assert.Equal(t, true, got["reachable"])
}

func TestTestOriginStillAnswersWhenItCannotSaveTheResult(t *testing.T) {
	inner := actionmock.NewBackend(t)
	id := uuid.New()
	zoneWith(
		t,
		inner,
		id,
		map[string]any{
			"hostname":       "shop.example.com",
			"originAddress":  originServer(t, ""),
			"originProtocol": "http",
		},
	)
	inner.EXPECT().
		Update(mock.Anything, model.Zones, id, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(action.Record{}, action.NewError(http.StatusConflict, "version_conflict", ""))

	got, err := NewService(Deps{
		Records: inner,
		Net:     netcheck.Config{AllowPrivateTargets: true},
	}).TestOrigin(context.Background(), testRC(), id)
	require.NoError(t, err, "a failed save does not hide the answer")
	assert.Equal(t, true, got["reachable"])
}

func TestTestOriginRefusesAZoneWithoutAnOrigin(t *testing.T) {
	inner := actionmock.NewBackend(t)
	id := uuid.New()
	zoneWith(t, inner, id, map[string]any{"hostname": "shop.example.com"})

	_, err := NewService(Deps{Records: inner}).TestOrigin(context.Background(), testRC(), id)
	se, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, http.StatusBadRequest, se.Status)
}
