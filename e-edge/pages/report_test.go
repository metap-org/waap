package pages

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheBlockPageOffersAReportOnlyWithAToken(t *testing.T) {
	w := httptest.NewRecorder()
	Blocked(w, "18a2", "abc.def")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), `action="/__edge/report"`)
	assert.Contains(t, w.Body.String(), `value="abc.def"`)

	w = httptest.NewRecorder()
	Blocked(w, "18a2", "")
	assert.NotContains(t, w.Body.String(), "<form")
	assert.Contains(t, w.Body.String(), "18a2")
}

func TestTheReportAnswers(t *testing.T) {
	w := httptest.NewRecorder()
	ReportReceived(w, "18a2")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))

	w = httptest.NewRecorder()
	ReportRefused(w, http.StatusTooManyRequests, "Too many.")
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Contains(t, w.Body.String(), "Too many.")
}
