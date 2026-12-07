// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package zone

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

type handler struct{ zones *Service }

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var body web.WriteBody
	if !web.DecodeJSONBody(w, r, &body) {
		return
	}
	zone, err := h.zones.Create(r.Context(), web.RC(r), body.Data, body.Reason)
	web.Respond(w, http.StatusCreated, zone, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	zone, err := h.zones.Update(r.Context(), web.RC(r), id, body.Version, body.Data, body.Reason)
	web.Respond(w, http.StatusOK, zone, err)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.DeleteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	zone, err := h.zones.Delete(r.Context(), web.RC(r), id, body.Version, body.Reason)
	web.Respond(w, http.StatusOK, zone, err)
}

func (h *handler) transition(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	zone, err := h.zones.Transition(
		r.Context(),
		web.RC(r),
		id,
		r.PathValue("action"),
		body.Version,
		body.Data,
		body.Reason,
	)
	web.Respond(w, http.StatusOK, zone, err)
}
