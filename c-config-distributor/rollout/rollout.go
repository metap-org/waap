// Package rollout decides when a zone's config version runs on every edge node and says so to
// management once (UC-47, docs/delivery/management/07-phien-ban-cau-hinh.md, D8).
//
// Each edge node reports, every 30 seconds, the version it runs for each zone (/ingest/status);
// the report is kept for two minutes (distribute.NodeTTL), so a node that stops reporting stops
// counting. A version is rolled out when every live node reports it for its zone: a node that does
// not have the zone yet has not got it. The state lives in Redis, so any number of control-plane
// processes can check; management keeps the first mark and ignores the rest.
package rollout

import (
	"context"
	"log/slog"
	stdsync "sync"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/c-config-distributor/distribute"
	"github.com/metap-org/waap/c-config-distributor/ports"
)

// Tracker marks the rollout of each zone's version.
type Tracker struct {
	nodes  ports.NodeStore
	marker ports.RolloutSink
	now    func() time.Time
	mu     stdsync.Mutex
	// marked is, by zone, the content version already marked, so a steady fleet costs management
	// nothing.
	marked map[string]int64
}

// NewTracker reads the nodes' reports from nodes and marks through marker.
func NewTracker(nodes ports.NodeStore, marker ports.RolloutSink) *Tracker {
	return &Tracker{
		nodes:  nodes,
		marker: marker,
		now:    time.Now,
		marked: map[string]int64{},
	}
}

// WithClock replaces the clock the marks are timed by (tests).
func (t *Tracker) WithClock(now func() time.Time) *Tracker {
	t.now = now
	return t
}

// Check marks every version that now runs on every live node. A mark that fails is tried again at
// the next check.
func (t *Tracker) Check(ctx context.Context) error {
	live, err := t.nodes.LiveNodes(ctx)
	if err != nil {
		return err
	}
	at := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for zone, version := range everywhere(live) {
		if t.marked[zone] == version {
			continue
		}
		done, err := t.marker.MarkRolledOut(ctx, zone, version, len(live), at)
		if err != nil {
			slog.Warn("rollout not marked", "zone_id", zone, standard.LogError, err)
			continue
		}
		if done {
			t.marked[zone] = version
		}
	}
	return nil
}

// everywhere is, by zone, the version every live node reports for it; a zone some node runs
// another version of, or does not have, is left out.
func everywhere(live []distribute.NodeStatus) map[string]int64 {
	out := map[string]int64{}
	if len(live) == 0 {
		return out
	}
	for zone, version := range live[0].Zones {
		same := true
		for _, node := range live[1:] {
			if v, ok := node.Zones[zone]; !ok || v != version {
				same = false
				break
			}
		}
		if same {
			out[zone] = version
		}
	}
	return out
}

// Run checks every interval until shutdown is closed.
func (t *Tracker) Run(ctx context.Context, interval time.Duration, shutdown <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-shutdown:
			return
		case <-ticker.C:
			if err := t.Check(ctx); err != nil {
				slog.Warn("rollout check failed", standard.LogError, err)
			}
		}
	}
}
