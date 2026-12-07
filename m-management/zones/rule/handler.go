// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package rule

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

// handler serves one entity.
type handler struct {
	entity string
	rules  *Service
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var body web.WriteBody
	if !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.rules.Create(r.Context(), h.entity, web.RC(r), body.Data, body.Reason)
	web.Respond(w, http.StatusCreated, rec, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	var body web.WriteBody
	if !ok || !web.DecodeJSONBody(w, r, &body) {
		return
	}
	rec, err := h.rules.Update(
		r.Context(),
		h.entity,
		web.RC(r),
		id,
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
	rec, err := h.rules.Delete(r.Context(), h.entity, web.RC(r), id, body.Version, body.Reason)
	web.Respond(w, http.StatusOK, rec, err)
}
