// Layer: APP · handler. HTTP only, for the actions of a zone: each takes the call's {"input": {...}} envelope, like every declared action.

package zone

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/policy"
)

func (h *handler) enableUnderAttack(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in struct {
		// Hours the mode stays on; 0 means DefaultUnderAttackHours.
		Hours int `json:"hours"`
	}
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	view, err := h.zones.EnableUnderAttack(r.Context(), web.RC(r), id, in.Hours)
	web.Respond(w, http.StatusOK, view, err)
}

func (h *handler) disableUnderAttack(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	view, err := h.zones.DisableUnderAttack(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, view, err)
}

func (h *handler) verifyDNS(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.zones.VerifyDNS(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) testOrigin(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.zones.TestOrigin(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) validatePolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.zones.ValidatePolicy(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) syncConfigState(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.zones.SyncConfigState(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) applyPreset(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in struct {
		Preset string `json:"preset"`
	}
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.zones.ApplyPreset(r.Context(), web.RC(r), id, in.Preset)
	web.Respond(w, http.StatusOK, out, err)
}

// Actions on no zone in particular.

func (h *handler) exportData(w http.ResponseWriter, r *http.Request) {
	if !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.zones.ExportData(r.Context(), web.RC(r))
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) resolveHostname(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hostname string `json:"hostname"`
	}
	if !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.zones.ResolveHostname(r.Context(), in.Hostname)
	web.Respond(w, http.StatusOK, out, err)
}

func (h *handler) probeOrigin(w http.ResponseWriter, r *http.Request) {
	var in ProbeOriginInput
	if !web.DecodeActionInput(w, r, &in) {
		return
	}
	web.Respond(w, http.StatusOK, h.zones.ProbeOrigin(r.Context(), in), nil)
}

func (h *handler) planUsage(w http.ResponseWriter, r *http.Request) {
	var in policy.UsageIn
	if !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.zones.PlanUsage(r.Context(), web.RC(r), in)
	web.Respond(w, http.StatusOK, out, err)
}
