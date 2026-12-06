// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package changes

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

type handler struct{ changes Service }

// Each action takes the call's {"input": {...}} envelope, like every declared action.

func (h handler) propose(w http.ResponseWriter, r *http.Request) {
	zoneID, ok := web.RecordID(w, r)
	var in ProposeInput
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.changes.Propose(r.Context(), web.RC(r), zoneID, in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) proposeGlobal(w http.ResponseWriter, r *http.Request) {
	var in ProposeInput
	if !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.changes.ProposeGlobal(r.Context(), web.RC(r), in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) revise(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in ReviseInput
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.changes.Revise(r.Context(), web.RC(r), id, in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) submit(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.changes.Submit(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in DecideInput
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.changes.Approve(r.Context(), web.RC(r), id, in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) reject(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in DecideInput
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.changes.Reject(r.Context(), web.RC(r), id, in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) cancel(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.changes.Cancel(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}
