// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package account

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

type handler struct{ accounts *Service }

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var body web.WriteBody
	if !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.accounts.Create(r.Context(), web.RC(r), body.Data, body.Reason)
	web.Respond(w, http.StatusCreated, rec, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.accounts.Update(r.Context(), web.RC(r), id, body.Version, body.Data, body.Reason)
	web.Respond(w, http.StatusOK, rec, err)
}

func (h *handler) transition(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.accounts.Transition(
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
	rec, err := h.accounts.Delete(r.Context(), web.RC(r), id, body.Version, body.Reason)
	web.Respond(w, http.StatusOK, rec, err)
}
