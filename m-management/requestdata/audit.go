// Layer: APP · routes. A record's history, with request data hidden (UC-09, ADR-0052).

package requestdata

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// audited are the entities with request data that keep a history (security events keep none).
var audited = []string{model.Incidents, model.FalsePositives}

// History reads one record's audit entries; action.Service is the implementation.
type History interface {
	ListAuditEvents(
		ctx context.Context,
		entity string,
		recordID uuid.UUID,
		q action.AuditQuery,
		rc *permission.RequestContext,
	) (action.AuditPage, error)
}

// AuditRoutes serves the history of the audited entities in place of metap's generic route (the
// more specific pattern wins): metap masks a diff by field policy only, and this rule is not one.
func AuditRoutes(records func(*web.State) action.Backend) web.Mount {
	return func(r *web.Router, state *web.State) {
		b := New(records(state), state.BaseRecords(), state.Permissions)
		authed := web.Authenticated(r, state)
		for _, entity := range audited {
			authed.Get(
				"/api/"+entity+"/{recordId}/audit-events",
				b.history(entity, state.Crud, web.RC),
			)
		}
	}
}

// history is the handler; caller reads who is asking (web.RC, set by the access group).
func (b Backend) history(
	entity string,
	history History,
	caller func(*http.Request) *permission.RequestContext,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("recordId"))
		if err != nil {
			web.Error(w, action.NotFound(""))
			return
		}
		q, err := auditQuery(r)
		if err != nil {
			web.Error(w, err)
			return
		}
		rc := caller(r)
		page, err := history.ListAuditEvents(r.Context(), entity, id, q, rc)
		if err == nil {
			err = b.hideHistory(r.Context(), entity, id, rc, &page)
		}
		if err != nil {
			web.Error(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"data": page.Data,
			"page": map[string]any{"nextCursor": page.NextCursor},
		})
	}
}

// auditQuery reads the parameters metap's own history route takes.
func auditQuery(r *http.Request) (action.AuditQuery, error) {
	values := r.URL.Query()
	list := func(name string) []string {
		return strings.FieldsFunc(
			values.Get(name),
			func(c rune) bool { return c == ',' || c == ' ' },
		)
	}
	q := action.AuditQuery{
		IncludeChildren: values.Get("includeChildren") == "true",
		Entities:        list("entities"),
		Actions:         list("actions"),
	}
	if raw := values.Get("actor"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return q, action.BadRequest("`actor` must be a user id.")
		}
		q.ActorUserID = &id
	}
	for name, dst := range map[string]**time.Time{"from": &q.From, "to": &q.To} {
		if raw := values.Get(name); raw != "" {
			at, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return q, action.BadRequest("`" + name + "` must be an RFC 3339 time.")
			}
			*dst = &at
		}
	}
	if raw := values.Get("cursor"); raw != "" {
		q.Cursor = &raw
	}
	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return q, action.BadRequest("`limit` must be a positive integer.")
		}
		q.Limit = n
	}
	return q, nil
}

// hideHistory removes request data from the diffs of record id unless the caller sees it. A record
// that can no longer be read (deleted) has no zone to judge by, so it is hidden.
func (b Backend) hideHistory(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	rc *permission.RequestContext,
	page *action.AuditPage,
) error {
	s, err := b.sight(ctx, rc)
	if err != nil || s.all || len(page.Data) == 0 {
		return err
	}
	if current, err := b.Backend.Get(ctx, entity, id, rc); err == nil {
		zone := text(current.Record.Data[model.FieldZoneID])
		if err := b.learn(ctx, rc, s, []string{zone}); err != nil {
			return err
		}
		if s.sees(zone) {
			return nil
		}
	}
	for i := range page.Data {
		page.Data[i].Diff = hiddenDiff(entity, page.Data[i].Diff)
	}
	return nil
}

// hiddenDiff is a {field: {before, after}} diff without request data.
func hiddenDiff(entity string, diff json.RawMessage) json.RawMessage {
	var fields map[string]map[string]json.RawMessage
	if err := json.Unmarshal(diff, &fields); err != nil {
		return json.RawMessage("{}")
	}
	for _, f := range masked[entity] {
		delete(fields, f)
	}
	if entity == model.Incidents {
		for side, raw := range fields[model.FieldTitle] {
			if title := text(raw); title != "" {
				fields[model.FieldTitle][side], _ = json.Marshal(
					titleAddress.ReplaceAllString(title, hiddenAddress),
				)
			}
		}
	}
	out, _ := json.Marshal(fields)
	return out
}
