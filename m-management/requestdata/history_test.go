package requestdata_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/audit"
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/requestdata"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const titled = `{"title":{"after":"1 event from 203.0.113.7 in 1m"}}`

// history answers one entry and keeps what it was asked.
type history struct {
	asked action.AuditQuery
	err   error
}

func (h *history) ListAuditEvents(
	_ context.Context,
	_ string,
	_ uuid.UUID,
	q action.AuditQuery,
	_ *permission.RequestContext,
) (action.AuditPage, error) {
	h.asked = q
	return action.AuditPage{Data: []audit.Row{{Diff: json.RawMessage(titled)}}}, h.err
}

func (f *fixture) history(h *history, id, params string) (int, string) {
	req := httptest.NewRequest(http.MethodGet, "/?"+params, nil)
	req.SetPathValue("recordId", id)
	w := httptest.NewRecorder()
	caller := func(*http.Request) *permission.RequestContext { return f.who }
	requestdata.HistoryRoute(f.b, model.Incidents, h, caller)(w, req)
	return w.Code, w.Body.String()
}

func TestARecordsHistoryIsHiddenByItsZone(t *testing.T) {
	f := newFixture()
	open, closed := uuid.New(), uuid.New()
	f.records.Store(model.Incidents, open, map[string]any{model.FieldZoneID: f.open.String()})
	f.records.Store(model.Incidents, closed, map[string]any{model.FieldZoneID: f.closed.String()})

	for id, address := range map[uuid.UUID]string{open: "203.0.113.7", closed: "…", uuid.New(): "…"} {
		code, body := f.history(&history{}, id.String(), "")
		require.Equal(t, http.StatusOK, code, body)
		assert.Contains(t, body, "from "+address+" in")
	}
}

func TestAHistoryIsAskedForAsMetapsRouteTakesIt(t *testing.T) {
	f := newFixture()
	h := &history{}
	actor := uuid.New()
	code, body := f.history(h, uuid.NewString(),
		"includeChildren=true&entities=a,b&actions=update&limit=5&cursor=c&actor="+actor.String()+
			"&from=2026-01-02T03:04:05Z&to=2026-01-03T03:04:05Z")
	require.Equal(t, http.StatusOK, code, body)
	cursor, from := "c", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	to := from.AddDate(0, 0, 1)
	assert.Equal(t, action.AuditQuery{
		Limit:           5,
		Cursor:          &cursor,
		IncludeChildren: true,
		Entities:        []string{"a", "b"},
		Actions:         []string{"update"},
		ActorUserID:     &actor,
		From:            &from,
		To:              &to,
	}, h.asked)

	for _, params := range []string{"actor=x", "from=x", "limit=0"} {
		code, _ := f.history(h, uuid.NewString(), params)
		assert.Equal(t, http.StatusBadRequest, code, params)
	}
	code, _ = f.history(h, "x", "")
	assert.Equal(t, http.StatusNotFound, code)
}

func TestAHistoryThatCannotBeJudgedIsNotAnswered(t *testing.T) {
	f := newFixture()
	code, _ := f.history(&history{err: errors.New("down")}, uuid.NewString(), "")
	assert.Equal(t, http.StatusInternalServerError, code)
	f.perms.err = errors.New("down")
	code, body := f.history(&history{}, uuid.NewString(), "")
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.NotContains(t, body, "203.0.113.7")
}

func TestOneWithoutTheRightChangesNoRequestData(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	id := uuid.New()
	f.records.Store(model.FalsePositives, id,
		map[string]any{model.FieldZoneID: f.closed.String(), "sourceIp": "203.0.113.7"})
	for _, data := range []action.Object{
		obj(map[string]any{"sourceIp": "198.51.100.1"}),
		obj(map[string]any{model.FieldZoneID: f.open.String()}),
	} {
		_, err := f.b.Update(ctx, model.FalsePositives, id, 1, data, f.who, nil)
		require.Error(t, err)
		_, err = f.b.Transition(ctx, model.FalsePositives, id, action.Move{}, data, f.who, nil)
		require.Error(t, err)
	}
	// An empty value changes nothing, and is left out.
	_, err := f.b.Update(ctx, model.FalsePositives, id, 1,
		obj(map[string]any{"sourceIp": ""}), f.who, nil)
	require.NoError(t, err)
}

func TestTheHistoryRoutesMount(t *testing.T) {
	r := router.New()
	requestdata.AuditRoutes(func(*web.State) action.Backend { return nil })(r, &web.State{})
	assert.Len(t, r.Routes(), 2)
}

func TestAHiddenTitleSavedBackKeepsTheStoredOne(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	update := func(zone uuid.UUID, title string) error {
		id := uuid.New()
		f.records.Store(model.Incidents, id, map[string]any{
			model.FieldZoneID: zone.String(),
			model.FieldTitle:  "1 event from 203.0.113.7 in 1m",
		})
		_, err := f.b.Update(ctx, model.Incidents, id, 1,
			obj(map[string]any{model.FieldTitle: title}), f.who, nil)
		return err
	}
	closed, open := f.closed, f.open
	require.NoError(t, update(closed, "1 event from … in 1m"))
	require.Error(t, update(closed, "2 events from … in 1m"))
	require.NoError(t, update(closed, "renamed"))
	require.NoError(t, update(open, "2 events from … in 1m"), "they see this zone")
	_, err := f.b.Update(ctx, model.Incidents, uuid.New(), 1,
		obj(map[string]any{model.FieldTitle: "gone"}), f.who, nil)
	require.Error(t, err, "a record that cannot be read")

	f.perms.scopedErr = errors.New("down")
	require.Error(t, update(open, "x"))
	f.perms.err = errors.New("down")
	require.Error(t, update(open, "x"))
}

func TestASearchCountsAsAskingAboutRequestData(t *testing.T) {
	f := newFixture()
	term := "203"
	_, err := f.b.List(context.Background(), model.FalsePositives,
		query.ListInput{Search: &term}, f.who)
	require.Error(t, err)
}

func TestAHistoryWhoseZoneCannotBeJudgedFails(t *testing.T) {
	f := newFixture()
	id := uuid.New()
	f.records.Store(model.Incidents, id, map[string]any{model.FieldZoneID: f.open.String()})
	f.perms.scopedErr = errors.New("down")
	code, body := f.history(&history{}, id.String(), "")
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.NotContains(t, body, "203.0.113.7")
}
