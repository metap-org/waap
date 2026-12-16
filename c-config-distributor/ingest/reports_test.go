package ingest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
)

const aReport = `{"zoneId":"7d9f0c1e-2222-4b7a-9c11-000000000001","rayId":"18a2",` +
	`"sourceIp":"203.0.113.7","requestPath":"/login","description":"logging in"}`

func postReport(h http.Handler, token, body string) int {
	req := httptest.NewRequest(http.MethodPost, "/ingest/reports", strings.NewReader(body))
	if token != "" {
		req.Header.Set("x-waf-ingest-token", token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestAReportIsRecordedInManagement(t *testing.T) {
	token := "s3cret"
	state := newState(t, 1, &token)
	sink := portsmock.NewReportSink(t)
	state.Reports = sink
	sink.EXPECT().RecordFalsePositive(mock.Anything, management.FalsePositive{
		ZoneID:      "7d9f0c1e-2222-4b7a-9c11-000000000001",
		RayID:       "18a2",
		SourceIP:    "203.0.113.7",
		RequestPath: "/login",
		Description: "logging in",
	}).Return(nil).Once()
	h := Router(state)

	assert.Equal(t, http.StatusUnauthorized, postReport(h, "", aReport))
	assert.Equal(t, http.StatusAccepted, postReport(h, token, aReport))
}

func TestWhatIsNotAReport(t *testing.T) {
	state := newState(t, 1, nil)
	h := Router(state)
	assert.Equal(t, http.StatusServiceUnavailable, postReport(h, "", aReport), "no sink")

	sink := portsmock.NewReportSink(t)
	state.Reports = sink
	assert.Equal(t, http.StatusBadRequest, postReport(h, "", `{not json`))
	for name, body := range map[string]string{
		"zone":        strings.Replace(aReport, "7d9f0c1e-2222-4b7a-9c11-000000000001", "z", 1),
		"address":     strings.Replace(aReport, "203.0.113.7", "nobody", 1),
		"ray":         strings.Replace(aReport, `"18a2"`, `""`, 1),
		"path":        strings.Replace(aReport, `"/login"`, `"/`+strings.Repeat("a", 4097)+`"`, 1),
		"description": strings.Replace(aReport, `"logging in"`, `" "`, 1),
		"contact":     strings.Replace(aReport, `}`, `,"contact":"`+strings.Repeat("a", 201)+`"}`, 1),
	} {
		assert.Equal(t, http.StatusBadRequest, postReport(h, "", body), name)
	}

	sink.EXPECT().
		RecordFalsePositive(mock.Anything, mock.Anything).
		Return(errors.New("down")).
		Once()
	assert.Equal(t, http.StatusBadGateway, postReport(h, "", aReport), "management did not take it")
}

// An event's ray id reaches the Analytics plane only when it has one.
func TestTheRayIDGoesWithTheEvent(t *testing.T) {
	sink := portsmock.NewEventSink(t)
	queue := make(chan EdgeEvent, 2)
	queue <- EdgeEvent{ZoneID: "z1", RayID: "18a2"}
	queue <- EdgeEvent{ZoneID: "z1"}
	close(queue)
	sink.EXPECT().WriteSecurityEvents(mock.Anything, mock.MatchedBy(func(p []map[string]any) bool {
		_, second := p[1]["rayId"]
		return len(p) == 2 && p[0]["rayId"] == "18a2" && !second
	})).Return(0, nil).Once()
	RunWriter(context.Background(), sink, queue, 10, make(chan struct{}))
}
