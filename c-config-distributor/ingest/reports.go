package ingest

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/waap/c-config-distributor/management"
)

// maxReportBodyBytes bounds one report: a description of at most 2000 characters and a few ids.
const maxReportBodyBytes = 16 << 10

// reportHandler takes a blocked visitor's report from the edge (e-edge/report) and records it in
// management. The edge has already checked that the visitor was blocked, from that address, within
// the hour; this checks the shape again, since the edge is trusted but not infallible.
func reportHandler(state *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(state, w, r) {
			return
		}
		if state.Reports == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "not_configured",
				"reports are not recorded by this control plane")
			return
		}
		var report management.FalsePositive
		if err := httpx.DecodeJSON(w, r, &report, maxReportBodyBytes); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, errcode.InvalidRequestBody, "malformed body")
			return
		}
		if problem := checkReport(report); problem != "" {
			httpx.WriteError(w, http.StatusBadRequest, errcode.ValidationFailed, problem)
			return
		}
		if err := state.Reports.RecordFalsePositive(r.Context(), report); err != nil {
			httpx.WriteError(w, http.StatusBadGateway, "report_not_recorded", err.Error())
			return
		}
		httpx.WriteJSON(
			w,
			http.StatusAccepted,
			map[string]any{"data": map[string]any{"recorded": true}},
		)
	}
}

// checkReport names what is wrong with a report, or returns "".
func checkReport(r management.FalsePositive) string {
	var problems []string
	if _, err := uuid.Parse(r.ZoneID); err != nil {
		problems = append(problems, "zoneId is not a uuid")
	}
	if _, err := netip.ParseAddr(r.SourceIP); err != nil {
		problems = append(problems, "sourceIp is not an address")
	}
	if r.RayID == "" || len(r.RayID) > 64 {
		problems = append(problems, "rayId is required (at most 64 characters)")
	}
	if len(r.RequestPath) > 4096 {
		problems = append(problems, "requestPath is longer than 4096 characters")
	}
	if strings.TrimSpace(r.Description) == "" || len(r.Description) > 2000 {
		problems = append(problems, "description is required (at most 2000 characters)")
	}
	if len(r.Contact) > 200 {
		problems = append(problems, "contact is longer than 200 characters")
	}
	return strings.Join(problems, "; ")
}

// authorized checks the edge's ingest token, when one is configured, and answers 401 if it is wrong.
func authorized(state *State, w http.ResponseWriter, r *http.Request) bool {
	// SecretEqual compares in constant time and never matches an empty token.
	if state.IngestToken != nil &&
		!httpx.SecretEqual(r.Header.Get("x-waf-ingest-token"), *state.IngestToken) {
		httpx.WriteError(w, http.StatusUnauthorized, errcode.Unauthorized, "invalid ingest token")
		return false
	}
	return true
}
