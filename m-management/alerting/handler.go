// Layer: APP · handler. HTTP only: read the request, call the service, write the answer.

package alerting

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
)

type handler struct{ alerting Service }

// Each action takes the call's {"input": {...}} envelope, like every declared action.

func (h handler) correlate(w http.ResponseWriter, r *http.Request) {
	var in CorrelateInput
	if !web.DecodeActionInput(w, r, &in) {
		return
	}
	out, err := h.alerting.Correlate(r.Context(), web.RC(r), in)
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) evaluate(w http.ResponseWriter, r *http.Request) {
	if !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.alerting.Evaluate(r.Context(), web.RC(r))
	web.Respond(w, http.StatusOK, out, err)
}

func (h handler) test(w http.ResponseWriter, r *http.Request) {
	id, ok := web.RecordID(w, r)
	if !ok || !web.DecodeActionInput(w, r, nil) {
		return
	}
	out, err := h.alerting.Test(r.Context(), web.RC(r), id)
	web.Respond(w, http.StatusOK, out, err)
}
