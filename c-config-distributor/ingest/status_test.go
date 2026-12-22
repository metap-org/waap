package ingest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/metap-org/waap/c-config-distributor/distribute"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
)

const (
	aZone   = "7d9f0c1e-2222-4b7a-9c11-000000000001"
	aStatus = `{"nodeId":"edge-1","zones":{"` + aZone + `":42}}`
)

func postStatus(h http.Handler, token, body string) int {
	req := httptest.NewRequest(http.MethodPost, "/ingest/status", strings.NewReader(body))
	if token != "" {
		req.Header.Set("x-waf-ingest-token", token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestANodesStatusIsKept(t *testing.T) {
	token := "s3cret"
	state := newState(t, 1, &token)
	nodes := portsmock.NewNodeStore(t)
	state.Nodes = nodes
	nodes.EXPECT().SaveNode(mock.Anything, distribute.NodeStatus{
		NodeID: "edge-1",
		Zones:  map[string]int64{aZone: 42},
	}).Return(nil).Once()
	h := Router(state)

	assert.Equal(t, http.StatusUnauthorized, postStatus(h, "", aStatus))
	assert.Equal(t, http.StatusNoContent, postStatus(h, token, aStatus))
}

func TestWhatIsNotAStatus(t *testing.T) {
	state := newState(t, 1, nil)
	h := Router(state)
	assert.Equal(t, http.StatusServiceUnavailable, postStatus(h, "", aStatus), "no store")

	nodes := portsmock.NewNodeStore(t)
	state.Nodes = nodes
	assert.Equal(t, http.StatusBadRequest, postStatus(h, "", `{not json`))
	for name, body := range map[string]string{
		"node":     strings.Replace(aStatus, `"edge-1"`, `" "`, 1),
		"long":     strings.Replace(aStatus, `"edge-1"`, `"`+strings.Repeat("n", 129)+`"`, 1),
		"zone":     strings.Replace(aStatus, aZone, "z", 1),
		"negative": strings.Replace(aStatus, "42", "-1", 1),
	} {
		assert.Equal(t, http.StatusBadRequest, postStatus(h, "", body), name)
	}
	many := make(map[string]int64, maxStatusZones+1)
	for i := 0; i <= maxStatusZones; i++ {
		many[strings.Repeat("x", i%3)+string(rune(i))] = 1
	}
	assert.Contains(t, checkStatus(distribute.NodeStatus{NodeID: "n", Zones: many}), "at most")

	nodes.EXPECT().SaveNode(mock.Anything, mock.Anything).Return(errors.New("down")).Once()
	assert.Equal(t, http.StatusServiceUnavailable, postStatus(h, "", aStatus))
}

func TestAStatusAddsItsRequestsToTheDay(t *testing.T) {
	state := newState(t, 1, nil)
	nodes := portsmock.NewNodeStore(t)
	sink := portsmock.NewRequestSink(t)
	day := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	state.Nodes, state.Requests, state.Now = nodes, sink, func() time.Time { return day }
	h := Router(state)
	body := `{"nodeId":"edge-1","zones":{"` + aZone + `":42},"requests":{"` + aZone + `":120}}`

	// The node is kept without its counts; the counts go to the day.
	nodes.EXPECT().SaveNode(mock.Anything, distribute.NodeStatus{
		NodeID: "edge-1",
		Zones:  map[string]int64{aZone: 42},
	}).Return(nil).Twice()
	sink.EXPECT().AddRequests(mock.Anything, day, map[string]int64{aZone: 120}).Return(nil).Once()
	assert.Equal(t, http.StatusNoContent, postStatus(h, "", body))

	// Not added: the edge keeps the counts for its next report.
	sink.EXPECT().AddRequests(mock.Anything, day, mock.Anything).Return(errors.New("down")).Once()
	assert.Equal(t, http.StatusServiceUnavailable, postStatus(h, "", body))

	for name, bad := range map[string]string{
		"zone":  strings.Replace(body, `"requests":{"`+aZone, `"requests":{"z`, 1),
		"count": strings.Replace(body, "120", "0", 1),
	} {
		assert.Equal(t, http.StatusBadRequest, postStatus(h, "", bad), name)
	}
	many := make(map[string]int64, maxStatusZones+1)
	for i := 0; i <= maxStatusZones; i++ {
		many[string(rune(i))] = 1
	}
	assert.Contains(t, checkStatus(distribute.NodeStatus{NodeID: "n", Requests: many}), "at most")
}

func TestTheClockDefaultsToNow(t *testing.T) {
	assert.WithinDuration(t, time.Now(), (&State{}).now(), time.Second)
}
