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
// Both go through the record service (never SQL) so findings get the same validation, permission and
// outbox treatment any portal-created record gets.
package scanning

import (
	"net/http"

	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints. The records need nothing beyond the record service's own rules
// (web.RecordRoutes); running a job and the scanner's callback are written here. Every route says
// who may call it by the gate it is registered through. Not listed, and still metap's: a record's
// audit events, workflow events and attachments.
func Routes(cfg Config) web.Mount {
	return func(r *web.Router, state *web.State) {
		Mount(r, state, cfg.Service(state))
	}
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, scans API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller

	web.RecordRoutes(authed, state, model.ScanJobs)
	web.RecordRoutes(authed, state, model.ScanFindings)

	// "Run scan now".
	authed.Group(web.CanRunAction(state, model.ScanJobs, model.ActionRun)).
		Post("/api/waf.scan_jobs/{id}/actions/run", web.RecordAction(scans.Run))

	// "Assign to me" on a finding.
	authed.Group(web.CanRunAction(state, model.ScanFindings, model.ActionClaim)).
		Post("/api/waf.scan_findings/{id}/actions/claim", web.RecordAction(scans.ClaimFinding))

	// The scanner posts as a signed-in caller (a service account); what they may do with the job is
	// decided by their own permissions on it. Its body is the findings themselves, not an action's input.
	authed.Post("/internal/scan-jobs/{id}/findings", func(w http.ResponseWriter, r *http.Request) {
		id, ok := web.RecordID(w, r)
		var in FindingsInput
		if !ok || !web.DecodeJSONBody(w, r, &in) {
			return
		}
		out, err := scans.SubmitFindings(r.Context(), web.RC(r), id, in)
		web.Respond(w, http.StatusOK, out, err)
	})
}
