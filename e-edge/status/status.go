// Package status tells the control plane which config version this node runs for each zone
// (UC-47, docs/delivery/management/07-phien-ban-cau-hinh.md, D8). The control plane keeps a node's
// report for two minutes, so a node that stops reporting stops counting; it writes a version's
// rollout to management once every live node runs it. The edge still never talks to management.
//
// A report also carries how many requests each zone served since the last report that went
// through (ADR-0053, D8): the control plane adds them up per day for the 10,000 requests a zone
// should see in log only before it blocks.
package status

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// Report is one node's report: its id and, by zone id, the config version it runs and the requests
// it served since the last report the control plane took.
type Report struct {
	NodeID   string           `json:"nodeId"`
	Zones    map[string]int64 `json:"zones"`
	Requests map[string]int64 `json:"requests,omitempty"`
}

// Counter counts the requests each zone serves. Add is on the request path, so it takes no lock
// once a zone has been seen.
type Counter struct {
	zones sync.Map // zone id -> *atomic.Int64
}

// Add counts one request of zone.
func (c *Counter) Add(zone string) {
	n, ok := c.zones.Load(zone)
	if !ok {
		n, _ = c.zones.LoadOrStore(zone, new(atomic.Int64))
	}
	n.(*atomic.Int64).Add(1)
}

// Take returns the counts since the last Take and starts them again from zero; nil when none.
func (c *Counter) Take() map[string]int64 {
	var out map[string]int64
	c.zones.Range(func(zone, n any) bool {
		if v := n.(*atomic.Int64).Swap(0); v > 0 {
			if out == nil {
				out = map[string]int64{}
			}
			out[zone.(string)] = v
		}
		return true
	})
	return out
}

// giveBack adds counts that could not be reported to the next report.
func (c *Counter) giveBack(counts map[string]int64) {
	for zone, v := range counts {
		n, _ := c.zones.LoadOrStore(zone, new(atomic.Int64))
		n.(*atomic.Int64).Add(v)
	}
}

// Reporter posts this node's reports to the control plane.
type Reporter struct {
	URL    string
	Token  *string // the ingest token, as for events
	NodeID string
	Client *http.Client
	// Requests is this node's request counter; nil reports none.
	Requests *Counter
}

// Send posts one report and says whether the control plane took it. Request counts it could not
// deliver go into the next report.
func (r Reporter) Send(ctx context.Context, zones map[string]int64) error {
	var counts map[string]int64
	if r.Requests != nil {
		counts = r.Requests.Take()
	}
	err := r.send(ctx, zones, counts)
	if err != nil && r.Requests != nil {
		r.Requests.giveBack(counts)
	}
	return err
}

func (r Reporter) send(ctx context.Context, zones, counts map[string]int64) error {
	if zones == nil {
		zones = map[string]int64{}
	}
	body, _ := json.Marshal(Report{
		NodeID:   r.NodeID,
		Zones:    zones,
		Requests: counts,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
	if r.Token != nil {
		req.Header.Set("x-waf-ingest-token", *r.Token)
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("control plane answered %d", resp.StatusCode)
	}
	return nil
}

// Run reports versions() at once and then every interval until shutdown is closed. A report that
// fails is logged and not retried: the next one says the same, and a node silent for two minutes
// only stops counting toward a rollout, it serves traffic as before.
func Run(
	ctx context.Context,
	r Reporter,
	versions func() map[string]int64,
	interval time.Duration,
	shutdown <-chan struct{},
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := r.Send(ctx, versions()); err != nil {
			slog.Warn("status report not sent", "node_id", r.NodeID, standard.LogError, err)
		}
		select {
		case <-shutdown:
			return
		case <-ticker.C:
		}
	}
}
