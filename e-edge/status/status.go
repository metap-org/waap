// Package status tells the control plane which config version this node runs for each zone
// (UC-47, docs/delivery/management/07-phien-ban-cau-hinh.md, D8). The control plane keeps a node's
// report for two minutes, so a node that stops reporting stops counting; it writes a version's
// rollout to management once every live node runs it. The edge still never talks to management.
package status

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// Report is one node's report: its id and, by zone id, the config version it runs.
type Report struct {
	NodeID string           `json:"nodeId"`
	Zones  map[string]int64 `json:"zones"`
}

// Reporter posts this node's reports to the control plane.
type Reporter struct {
	URL    string
	Token  *string // the ingest token, as for events
	NodeID string
	Client *http.Client
}

// Send posts one report and says whether the control plane took it.
func (r Reporter) Send(ctx context.Context, zones map[string]int64) error {
	if zones == nil {
		zones = map[string]int64{}
	}
	body, _ := json.Marshal(Report{
		NodeID: r.NodeID,
		Zones:  zones,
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
