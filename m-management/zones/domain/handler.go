// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package domain

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

type handler struct{ domains *Service }

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var body web.WriteBody
	if !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.domains.Create(r.Context(), web.RC(r), body.Data, body.Reason)
	web.Respond(w, http.StatusCreated, rec, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.domains.Update(r.Context(), web.RC(r), id, body.Version, body.Data, body.Reason)
	web.Respond(w, http.StatusOK, rec, err)
}

func (h *handler) transition(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.domains.Transition(
		r.Context(),
		web.RC(r),
		id,
		r.PathValue("action"),
		body.Version,
		body.Data,
		body.Reason,
	)
	web.Respond(w, http.StatusOK, rec, err)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.DeleteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.domains.Delete(r.Context(), web.RC(r), id, body.Version, body.Reason)
	web.Respond(w, http.StatusOK, rec, err)
}

// verifyDNS is the action verifyDns; its input is the call's {"input": {...}} envelope.
func (h *handler) verifyDNS(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var in VerifyInput
	if !ok || !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.domains.Verify(r.Context(), web.RC(r), id, in)
	web.Respond(w, http.StatusOK, out, err)
}
