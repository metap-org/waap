// Package api is the Analytics plane's HTTP surface: batch ingest (control-plane writes here) and
// the query API (Management reads here, on behalf of a portal user). Errors use the platform's
// {"error":{"code","message"}} shape so Management can pass them through unchanged.
//
// Every route but /health needs a verified platform token; the tenant comes from that token.
// Ingest additionally needs the deployment's ingest secret when one is configured: a portal
// user's token alone must not be able to forge events for its own tenant.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/httpx"

	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/a-api/auth"
	"github.com/metap-org/waap/a-api/events"
	"github.com/metap-org/waap/a-api/store"
	"github.com/metap-org/waap/a-api/traffic"
)

const (
	MaxIngestEvents = 1000
	maxBodyBytes    = 4 << 20
	IngestHeader    = "X-Analytics-Ingest-Token"
)

type Server struct {
	Events store.EventRepository
	// Traffic keeps each zone's daily request counts (D8); nil answers 503 on its routes.
	Traffic     store.TrafficRepository
	Verifier    auth.Verifier
	IngestToken string // empty = no ingest secret required (dev only)
	Now         func() time.Time
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)

	authed := http.NewServeMux()
	authed.HandleFunc("POST /v1/security-events/ingest", s.ingest)
	authed.HandleFunc("GET /v1/security-events", s.list)
	authed.HandleFunc("GET /v1/security-events/{id}", s.get)
	authed.HandleFunc("POST /v1/security-events/aggregate", s.aggregate)
	authed.HandleFunc("POST /v1/zone-requests/ingest", s.ingestRequests)
	authed.HandleFunc("GET /v1/zone-requests", s.requests)
	mux.Handle("/v1/", auth.Middleware(s.Verifier, writeError)(authed))
	return httpx.Recover(mux)
}

// The one JSON/error shape lives in kit/httpx; these keep the call sites short.
var (
	writeJSON  = httpx.WriteJSON
	writeError = httpx.WriteError
)

// fail maps a store/planner error to a response; anything unexpected is logged, not echoed.
func fail(w http.ResponseWriter, err error) {
	var inv *events.InvalidQueryError
	switch {
	case errors.As(err, &inv):
		writeError(w, http.StatusBadRequest, "invalid_query", inv.Message)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Security event not found.")
	default:
		slog.Error("analytics query failed", standard.LogError, err)
		writeError(w, http.StatusInternalServerError, errcode.InternalError, "Internal error.")
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Events.Ping(r.Context()); err != nil {
		writeJSON(
			w,
			http.StatusServiceUnavailable,
			map[string]any{"status": "degraded", "checks": map[string]bool{"clickhouse": false}},
		)
		return
	}
	writeJSON(
		w,
		http.StatusOK,
		map[string]any{"status": "ok", "checks": map[string]bool{"clickhouse": true}},
	)
}

type rejection struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// mayIngest refuses a write without the ingest secret, or with a read token.
func (s *Server) mayIngest(w http.ResponseWriter, r *http.Request) bool {
	if s.IngestToken != "" && !httpx.SecretEqual(r.Header.Get(IngestHeader), s.IngestToken) {
		writeError(w, http.StatusForbidden, errcode.Forbidden, "missing or wrong ingest token")
		return false
	}
	id, _ := auth.FromContext(r.Context())
	if id.Read {
		writeError(w, http.StatusForbidden, errcode.Forbidden, "a read token cannot ingest")
		return false
	}
	return true
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	if !s.mayIngest(w, r) {
		return
	}
	var body struct {
		Events []events.Incoming `json:"events"`
	}
	if err := httpx.DecodeJSON(w, r, &body, maxBodyBytes); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			writeError(
				w,
				http.StatusRequestEntityTooLarge,
				errcode.PayloadTooLarge,
				"ingest body is too large",
			)
			return
		}
		writeError(w, http.StatusBadRequest, "malformed_body", "body must be {\"events\": [...]}")
		return
	}
	if len(body.Events) > MaxIngestEvents {
		writeError(
			w,
			http.StatusRequestEntityTooLarge,
			"too_many_events",
			"at most "+strconv.Itoa(MaxIngestEvents)+" events per request",
		)
		return
	}
	now := s.now()
	valid := make([]events.Event, 0, len(body.Events))
	rejected := []rejection{}
	for i, in := range body.Events {
		e, err := in.Validate(now)
		if err != nil {
			rejected = append(rejected, rejection{
				Index: i,
				Error: err.Error(),
			})
			continue
		}
		valid = append(valid, e)
	}
	if err := s.Events.Insert(r.Context(), valid); err != nil {
		slog.Error("inserting security events", standard.LogError, err, "count", len(valid))
		writeError(
			w,
			http.StatusServiceUnavailable,
			"store_unavailable",
			"could not store events; retry",
		)
		return
	}
	writeJSON(
		w,
		http.StatusAccepted,
		map[string]any{"data": map[string]any{"accepted": len(valid), "rejected": rejected}},
	)
}

// listParams: every allowlisted field is an equality filter; since/until/sort/limit/cursor are
// the rest. An unknown parameter is an error rather than silently ignored.
func listQuery(r *http.Request) (events.ListQuery, error) {
	q := events.ListQuery{Filters: map[string]string{}}
	values := r.URL.Query()
	var since, until string
	for key, vals := range values {
		v := vals[0]
		switch key {
		case "since":
			since = v
		case "until":
			until = v
		case "limit":
			n, err := strconv.Atoi(v)
			if err != nil {
				return q, &events.InvalidQueryError{Message: "limit must be a number"}
			}
			q.Limit = n
		case "cursor":
			q.Cursor = v
		case "sort":
			switch v {
			case "occurredAt":
				q.Ascending = true
			case "-occurredAt", "":
			default:
				return q, &events.InvalidQueryError{
					Message: "sort must be occurredAt or -occurredAt",
				}
			}
		default:
			q.Filters[key] = v
		}
	}
	tr, err := events.ParseTimeRange(since, until)
	if err != nil {
		return q, err
	}
	q.Range = tr
	return q, nil
}

// readScope is what the caller may read, taken from their verified token. A token that is not a read
// token (the control plane's ingest token, any ordinary platform token) reads nothing: there is no
// default of "the whole tenant".
func readScope(w http.ResponseWriter, r *http.Request) (scope.Scope, bool) {
	id, _ := auth.FromContext(r.Context())
	sc, ok := id.Scope()
	if !ok {
		writeError(
			w,
			http.StatusForbidden,
			errcode.Forbidden,
			"events are read with a read token issued by management",
		)
		return scope.Scope{}, false
	}
	return sc, true
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	sc, ok := readScope(w, r)
	if !ok {
		return
	}
	q, err := listQuery(r)
	if err != nil {
		fail(w, err)
		return
	}
	page, err := s.Events.List(r.Context(), sc, q)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": page})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	sc, ok := readScope(w, r)
	if !ok {
		return
	}
	eventID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "Security event not found.")
		return
	}
	e, err := s.Events.Get(r.Context(), sc, eventID)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": e})
}

func (s *Server) aggregate(w http.ResponseWriter, r *http.Request) {
	sc, ok := readScope(w, r)
	if !ok {
		return
	}
	var q events.AggregateQuery
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(
				w,
				http.StatusRequestEntityTooLarge,
				errcode.PayloadTooLarge,
				"aggregate spec is too large",
			)
			return
		}
		writeError(
			w,
			http.StatusBadRequest,
			"invalid_query",
			"malformed aggregate spec: "+strings.TrimPrefix(err.Error(), "json: "),
		)
		return
	}
	rows, err := s.Events.Aggregate(r.Context(), sc, q)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rows})
}

// maxRequestCounts bounds one request-count batch (one control plane flush).
const maxRequestCounts = 10_000

func (s *Server) trafficKept(w http.ResponseWriter) bool {
	if s.Traffic == nil {
		writeError(w, http.StatusServiceUnavailable, "not_configured",
			"request counts are not kept by this analytics plane")
		return false
	}
	return true
}

// ingestRequests adds the control plane's per-day request counts (D8). The batch is all or
// nothing: a count that does not check out refuses it, so the control plane does not add the
// rest twice when it retries.
func (s *Server) ingestRequests(w http.ResponseWriter, r *http.Request) {
	if !s.mayIngest(w, r) || !s.trafficKept(w) {
		return
	}
	var body struct {
		Counts []traffic.Count `json:"counts"`
	}
	if err := httpx.DecodeJSON(w, r, &body, maxBodyBytes); err != nil {
		writeError(w, http.StatusBadRequest, "malformed_body", "body must be {\"counts\": [...]}")
		return
	}
	if len(body.Counts) > maxRequestCounts {
		writeError(w, http.StatusRequestEntityTooLarge, "too_many_counts",
			"at most "+strconv.Itoa(maxRequestCounts)+" counts per request")
		return
	}
	now := s.now()
	rows := make([]traffic.Row, 0, len(body.Counts))
	for i, c := range body.Counts {
		row, err := c.Validate(now)
		if err != nil {
			writeError(w, http.StatusBadRequest, errcode.ValidationFailed,
				"count "+strconv.Itoa(i)+": "+err.Error())
			return
		}
		rows = append(rows, row)
	}
	if err := s.Traffic.AddRequests(r.Context(), rows); err != nil {
		slog.Error("adding request counts", standard.LogError, err, "count", len(rows))
		writeError(w, http.StatusServiceUnavailable, "store_unavailable",
			"could not store request counts; retry")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{"accepted": len(rows)}})
}

// requests is one zone's total from a day on: ?zoneId=&since=YYYY-MM-DD, read with a read token.
func (s *Server) requests(w http.ResponseWriter, r *http.Request) {
	sc, ok := readScope(w, r)
	if !ok || !s.trafficKept(w) {
		return
	}
	zoneID := r.URL.Query().Get("zoneId")
	since, err := time.Parse(traffic.DayLayout, r.URL.Query().Get("since"))
	if zoneID == "" || err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query",
			"zoneId and since (YYYY-MM-DD) are required")
		return
	}
	total, err := s.Traffic.Requests(r.Context(), sc, zoneID, since)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"zoneId":   zoneID,
		"since":    since.Format(traffic.DayLayout),
		"requests": total,
	}})
}
