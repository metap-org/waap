package ingest

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/waap/c-config-distributor/distribute"
)

const (
	// maxStatusZones bounds the zones one node reports at once.
	maxStatusZones = 50_000
	// maxStatusBodyBytes fits maxStatusZones zone ids with their versions.
	maxStatusBodyBytes = 4 << 20
	maxNodeIDLength    = 128
)

// statusHandler keeps an edge node's report of the config version it runs for each zone (UC-47,
// package rollout). The report replaces the node's previous one and is forgotten after
// distribute.NodeTTL, so a node that stops reporting stops counting toward a rollout.
func statusHandler(state *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(state, w, r) {
			return
		}
		if state.Nodes == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "not_configured",
				"node status is not kept by this control plane")
			return
		}
		var status distribute.NodeStatus
		if err := httpx.DecodeJSON(w, r, &status, maxStatusBodyBytes); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, errcode.InvalidRequestBody, "malformed body")
			return
		}
		if problem := checkStatus(status); problem != "" {
			httpx.WriteError(w, http.StatusBadRequest, errcode.ValidationFailed, problem)
			return
		}
		counts := status.Requests
		status.Requests = nil
		if err := state.Nodes.SaveNode(r.Context(), status); err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "status_not_saved", err.Error())
			return
		}
		// After the node is kept: a refusal here makes the edge send the counts again with its next
		// report, and saving the node twice changes nothing, so no count is added twice.
		if state.Requests != nil {
			if err := state.Requests.AddRequests(r.Context(), state.now(), counts); err != nil {
				httpx.WriteError(
					w,
					http.StatusServiceUnavailable,
					"requests_not_saved",
					err.Error(),
				)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// checkStatus names what is wrong with a node's report, or returns "".
func checkStatus(s distribute.NodeStatus) string {
	if strings.TrimSpace(s.NodeID) == "" || len(s.NodeID) > maxNodeIDLength {
		return fmt.Sprintf("nodeId is required (at most %d characters)", maxNodeIDLength)
	}
	if len(s.Zones) > maxStatusZones {
		return fmt.Sprintf("at most %d zones per report", maxStatusZones)
	}
	if len(s.Requests) > maxStatusZones {
		return fmt.Sprintf("at most %d zones of requests per report", maxStatusZones)
	}
	for zone, version := range s.Zones {
		if _, err := uuid.Parse(zone); err != nil {
			return fmt.Sprintf("zone %q is not a uuid", zone)
		}
		if version < 0 {
			return fmt.Sprintf("zone %s has a negative version", zone)
		}
	}
	for zone, n := range s.Requests {
		if _, err := uuid.Parse(zone); err != nil {
			return fmt.Sprintf("requests: zone %q is not a uuid", zone)
		}
		if n <= 0 {
			return fmt.Sprintf("requests: zone %s has no positive count", zone)
		}
	}
	return ""
}
