// Layer: APP · routes. Every endpoint of the scanning domain: scan jobs, findings, the run action and the scanner callback.

// The scanning domain's operations beyond generic CRUD.
//
// Scope boundary first, because it is easy to get wrong: this product does not scan. Running a
// DAST engine against a customer's site is a separate execution concern, the same way edge-plane
// is separate from the portal. What lives here is the portal-side half:
//
//   - the action waf.scan_jobs.run (run.go): hands a queued job to whatever scanner backend is
//     configured (SCANNER_URL) and moves the job's workflow along. With no scanner configured
//     it queues the job and says so, rather than pretending a scan happened.
//   - POST /internal/scan-jobs/{id}/findings — the callback a scanner posts results to. Creates
//     ScanFinding records and completes (or fails) the job in one call, so a scanner integration
//     needs exactly one endpoint and no knowledge of the workflow's state names.
//
// Both go through CrudService (never SQL) so findings get the same validation, permission and
// outbox treatment any portal-created record gets.
package scanning

import (
	"net/http"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints. The records need nothing beyond the record service's own rules
// (web.RecordRoutes); running a job and the scanner's callback are written here. Every route says
// who may call it by the gate it is registered through (TestRoutesHaveAnAccessRule). Not listed, and
// still metap's: a record's audit events, workflow events and attachments.
func Routes(cfg Config) web.Mount {
	return func(r *router.Router, state *web.State) {
		scans := Service{Records: state.Crud, Sink: action.NewSink(state.Router), Cfg: cfg}
		authed := web.Authenticated(r, state) // everything below needs a signed-in caller

		web.RecordRoutes(authed, state, model.ScanJobs)
		web.RecordRoutes(authed, state, model.ScanFindings)

		// "Run scan now".
		authed.Group(web.CanRunAction(state, model.ScanJobs, model.ActionRun)).Post("/api/waf.scan_jobs/{id}/actions/run",
			func(w http.ResponseWriter, r *http.Request) {
				id, ok := web.RecordID(w, r)
				if !ok || !web.DecodeActionInput(w, r, nil) {
					return
				}
				out, err := scans.Run(r.Context(), web.RC(r), id)
				web.Respond(w, http.StatusOK, out, err)
			})

		// The scanner posts as a signed-in caller (a service account); SubmitFindings still reads the
		// job through the caller's own permissions.
		authed.Post("/internal/scan-jobs/{id}/findings", func(w http.ResponseWriter, r *http.Request) { SubmitFindings(w, r, state) })
	}
}
