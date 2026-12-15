package scan

import (
	"net/http"

	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/model"
)

// Handler serves GET /health and POST /scans. A job must carry the shared token
// (Authorization: Bearer SCANNER_TOKEN) and pass Job.Validate; it is then queued and answered
// 202 at once: the results go to management's callback, not to this response.
func Handler(token string, pool *Pool) http.Handler {
	r := router.New()
	r.Use(httpx.Recover)
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"self": "ok"}})
	})
	r.Post("/scans", func(w http.ResponseWriter, req *http.Request) {
		presented, _ := httpx.BearerToken(req.Header.Get(standard.HeaderAuthorization))
		if !httpx.SecretEqual(presented, token) {
			httpx.WriteError(
				w,
				http.StatusUnauthorized,
				errcode.Unauthorized,
				"Invalid scanner token.",
			)
			return
		}
		var job Job
		if !httpx.DecodeJSONOrFail(w, req, &job) {
			return
		}
		if err := job.Validate(); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, errcode.ValidationFailed, err.Error())
			return
		}
		switch pool.Submit(job) {
		case Accepted:
			httpx.WriteJSON(
				w,
				http.StatusAccepted,
				map[string]any{"data": map[string]any{"queued": true}},
			)
		case Duplicate:
			httpx.WriteError(
				w,
				http.StatusConflict,
				model.ErrScanAlreadyInProgress,
				"This scan job is already queued or running.",
			)
		default:
			httpx.WriteError(
				w,
				http.StatusServiceUnavailable,
				model.ErrScannerUnavailable,
				"The scanner is busy or stopping; try again later.",
			)
		}
	})
	return r
}
