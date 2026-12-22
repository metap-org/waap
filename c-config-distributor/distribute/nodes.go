package distribute

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// NodeTTL is how long an edge node's status report is kept: a node silent for longer no longer
// counts toward a rollout (docs/delivery/management/07-phien-ban-cau-hinh.md, D8, Q5).
const NodeTTL = 2 * time.Minute

// nodeKeyPrefix keys one report per node. Control's own state, not part of the edge contract.
const nodeKeyPrefix = "waf:edge:status:"

// NodeStatus is what an edge node reports: by zone id, the config version it runs.
type NodeStatus struct {
	NodeID string           `json:"nodeId"`
	Zones  map[string]int64 `json:"zones"`
	// Requests each zone served since the node's last report taken (ADR-0053, D8). Not kept with
	// the node: the ingest handler adds them to the day in the analytics plane.
	Requests map[string]int64 `json:"requests,omitempty"`
}

// SaveNode keeps a node's report for NodeTTL, replacing its previous one.
func (d *Distributor) SaveNode(ctx context.Context, status NodeStatus) error {
	payload, _ := json.Marshal(status) // a string and a map of numbers: cannot fail
	if err := d.client.Set(ctx, nodeKeyPrefix+status.NodeID, payload, NodeTTL).Err(); err != nil {
		return fmt.Errorf("writing node status to redis: %w", err)
	}
	return nil
}

// LiveNodes is the report of every node heard from within NodeTTL. A report that cannot be read is
// left out, as if the node were silent.
func (d *Distributor) LiveNodes(ctx context.Context) ([]NodeStatus, error) {
	var keys []string
	iter := d.client.Scan(ctx, 0, nodeKeyPrefix+"*", 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("listing node statuses: %w", err)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := d.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("reading node statuses: %w", err)
	}
	return decodeNodes(values), nil
}

// decodeNodes reads the reports MGET answered: nil for a key that expired between the scan and
// the read.
func decodeNodes(values []any) []NodeStatus {
	out := make([]NodeStatus, 0, len(values))
	for _, v := range values {
		raw, ok := v.(string)
		if !ok {
			continue // expired between the scan and the read
		}
		var status NodeStatus
		if json.Unmarshal([]byte(raw), &status) == nil {
			out = append(out, status)
		}
	}
	return out
}
