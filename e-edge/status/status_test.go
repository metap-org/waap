package status_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/metap-org/waap/e-edge/status"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type collector struct {
	mu      sync.Mutex
	reports []status.Report
	tokens  []string
	code    int
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var got status.Report
	_ = json.NewDecoder(r.Body).Decode(&got)
	c.mu.Lock()
	c.reports = append(c.reports, got)
	c.tokens = append(c.tokens, r.Header.Get("x-waf-ingest-token"))
	code := c.code
	c.mu.Unlock()
	if code == 0 {
		code = http.StatusAccepted
	}
	w.WriteHeader(code)
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reports)
}

func TestSendPostsTheNodesVersionsWithTheIngestToken(t *testing.T) {
	c := &collector{}
	srv := httptest.NewServer(c)
	defer srv.Close()
	token := "secret"
	r := status.Reporter{
		URL:    srv.URL,
		Token:  &token,
		NodeID: "edge-1",
		Client: srv.Client(),
	}

	require.NoError(t, r.Send(context.Background(), map[string]int64{"z1": 42}))
	require.NoError(t, r.Send(context.Background(), nil))

	assert.Equal(t, []status.Report{
		{NodeID: "edge-1", Zones: map[string]int64{"z1": 42}},
		{NodeID: "edge-1", Zones: map[string]int64{}},
	}, c.reports, "a node with no zone still reports, so it counts as live")
	assert.Equal(t, []string{"secret", "secret"}, c.tokens)
}

func TestSendSaysWhenTheControlPlaneRefuses(t *testing.T) {
	c := &collector{code: http.StatusUnauthorized}
	srv := httptest.NewServer(c)
	defer srv.Close()
	r := status.Reporter{URL: srv.URL, Client: srv.Client()}

	assert.ErrorContains(t, r.Send(context.Background(), nil), "401")
	assert.Equal(t, []string{""}, c.tokens, "no token configured, none sent")

	r.URL = "http://127.0.0.1:0"
	assert.Error(t, r.Send(context.Background(), nil))
	r.URL = "://bad"
	assert.Error(t, r.Send(context.Background(), nil))
}

func TestRunReportsAtOnceAndOnEveryTick(t *testing.T) {
	c := &collector{code: http.StatusInternalServerError}
	srv := httptest.NewServer(c)
	defer srv.Close()
	r := status.Reporter{URL: srv.URL, NodeID: "edge-1", Client: srv.Client()}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		status.Run(context.Background(), r, func() map[string]int64 {
			return map[string]int64{"z1": 1}
		}, 5*time.Millisecond, stop)
	}()
	require.Eventually(t, func() bool { return c.count() >= 3 }, time.Second, time.Millisecond,
		"a refused report is logged and the next one goes out anyway")
	close(stop)
	<-done
}

func TestAReportCarriesTheRequestsSinceTheLastOneTaken(t *testing.T) {
	c := &collector{}
	srv := httptest.NewServer(c)
	defer srv.Close()
	counter := &status.Counter{}
	r := status.Reporter{
		URL:      srv.URL,
		NodeID:   "edge-1",
		Client:   srv.Client(),
		Requests: counter,
	}
	counter.Add("z1")
	counter.Add("z1")
	counter.Add("z2")
	require.NoError(t, r.Send(context.Background(), nil))
	require.NoError(t, r.Send(context.Background(), nil))
	assert.Equal(t, map[string]int64{"z1": 2, "z2": 1}, c.reports[0].Requests)
	assert.Nil(t, c.reports[1].Requests, "nothing served since: none sent")

	// A report the control plane refuses keeps its counts for the next one.
	counter.Add("z1")
	c.code = http.StatusServiceUnavailable
	require.Error(t, r.Send(context.Background(), nil))
	counter.Add("z1")
	c.code = 0
	require.NoError(t, r.Send(context.Background(), nil))
	assert.Equal(t, map[string]int64{"z1": 2}, c.reports[3].Requests)
}

func TestCountingIsSafeFromManyRequests(t *testing.T) {
	counter := &status.Counter{}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				counter.Add("z1")
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, map[string]int64{"z1": 5000}, counter.Take())
}
