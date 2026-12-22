package analytics_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/virtual"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answering is an Analytics API that always says the same thing.
func answering(t *testing.T, handler http.HandlerFunc) *analytics.Client {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return analytics.NewClient(server.URL)
}

func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
}

func TestClientErrors(t *testing.T) {
	list := func(c *analytics.Client, token string) error {
		until := time.Now()
		_, err := c.List(t.Context(), token, analytics.ListParams{
			Until:     &until,
			Ascending: true,
			Cursor:    "c",
		})
		return err
	}
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("{"))
	}
	for name, tc := range map[string]struct {
		client *analytics.Client
		token  string
		says   string
	}{
		"no token":      {analytics.NewClient("http://127.0.0.1:1"), "", "no caller token"},
		"unreachable":   {analytics.NewClient("http://127.0.0.1:1"), "t", "unreachable"},
		"bad address":   {analytics.NewClient("://bad"), "t", "scheme"},
		"no error body": {answering(t, status(500, "")), "t", "Internal Server Error"},
		"not JSON":      {answering(t, status(200, "<html>")), "t", "malformed"},
		"cut short":     {answering(t, cut), "t", "EOF"},
	} {
		assert.ErrorContains(t, list(tc.client, tc.token), tc.says, name)
	}
}

func TestRepository(t *testing.T) {
	_, signer := newSigner(t)
	event := `{"data":{"id":"7b0f8a52-58b8-4d1e-9d55-3f3e1b0f0a01","zoneId":"z"}}`
	repo := func(c *analytics.Client) *analytics.SecurityEventRepository {
		return &analytics.SecurityEventRepository{
			Client: c,
			Tokens: &analytics.ReadTokens{
				Signer: signer,
				Tenant: uuid.New(),
			},
		}
	}
	ctx, id, all := t.Context(), uuid.New(), scope.All()

	got, err := repo(answering(t, status(200, event))).FindOne(ctx, all, id)
	require.NoError(t, err)
	assert.Equal(t, "z", got.Data["zoneId"])
	_, err = repo(answering(t, status(404, ""))).FindOne(ctx, all, id)
	assert.ErrorIs(t, err, virtual.ErrNotFound)

	down := repo(answering(t, status(503, "")))
	_, err = down.Find(ctx, virtual.Query{Scope: all})
	assert.Equal(t, 503, actiontest.Status(err))
	_, err = down.Aggregate(ctx, virtual.AggQuery{
		Scope: all,
		Spec:  query.AggregateSpec{},
	})
	assert.Equal(t, 503, actiontest.Status(err))

	// Without a key, or limited on something Analytics cannot enforce, nothing is read.
	for _, r := range []*analytics.SecurityEventRepository{{Tokens: &analytics.ReadTokens{}}, repo(nil)} {
		s := all
		if r.Client == nil && r.Tokens.Signer != nil {
			s = all.Limit("account", "a")
		}
		_, err = r.Find(ctx, virtual.Query{Scope: s})
		assert.Equal(t, 403, actiontest.Status(err))
		_, err = r.FindOne(ctx, s, id)
		assert.Equal(t, 403, actiontest.Status(err))
		_, err = r.Aggregate(ctx, virtual.AggQuery{Scope: s})
		assert.Equal(t, 403, actiontest.Status(err))
	}
}

func TestReadTokens(t *testing.T) {
	_, signer := newSigner(t)
	tokens := &analytics.ReadTokens{
		Signer: signer,
		Tenant: uuid.New(),
	}
	got, err := tokens.ForScope(scope.All().Limit("zone")) // limited to no zone at all
	require.NoError(t, err)
	assert.NotEmpty(t, got)

	who := actiontest.Caller()
	who.TenantID = "x"
	_, err = tokens.AllZones(who)
	assert.Error(t, err)
	var none *analytics.ReadTokens
	_, err = none.AllZones(who)
	assert.Equal(t, 403, actiontest.Status(err))
}

func TestSweepsReturnRecords(t *testing.T) {
	srv, _, _ := fakeAnalyticsAPI(t)
	_, signer := newSigner(t)
	sweeps := analytics.Sweeps{
		Client: analytics.NewClient(srv.URL),
		Tokens: &analytics.ReadTokens{
			Signer: signer,
			Tenant: uuid.New(),
		},
		Limit: 5,
	}
	events, err := sweeps.Recent(t.Context(), actiontest.Caller(), nil, time.Now())
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.JSONEq(t, `"Rule 1"`, string(events[0].Data["triggeredByName"]))
	assert.JSONEq(t, "false", string(events[0].Data["enforced"]))
}

func TestAPlainFailureStaysInternal(t *testing.T) {
	_, signer := newSigner(t)
	sweeps := analytics.Sweeps{
		Client: answering(t, status(200, "<html>")),
		Tokens: &analytics.ReadTokens{
			Signer: signer,
			Tenant: uuid.New(),
		},
	}
	_, err := sweeps.Recent(t.Context(), actiontest.Caller(), nil, time.Now())
	assert.Equal(t, 500, actiontest.Status(err))
}

func TestFindPassesTheOrderAndTheCursor(t *testing.T) {
	_, signer := newSigner(t)
	var asked string
	client := answering(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"data":{"records":[]}}`))
	})
	repo := &analytics.SecurityEventRepository{
		Client: client,
		Tokens: &analytics.ReadTokens{
			Signer: signer,
			Tenant: uuid.New(),
		},
	}
	sort, cursor := "occurredAt", "next"
	_, err := repo.Find(t.Context(), virtual.Query{
		Scope:   scope.All(),
		Sort:    &sort,
		Cursor:  &cursor,
		Filters: [][2]string{{"action", ""}},
	})
	require.NoError(t, err)
	assert.Equal(t, "cursor=next&sort=occurredAt", asked)
}
