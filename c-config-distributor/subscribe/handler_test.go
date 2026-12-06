package subscribe

import (
	"context"
	"testing"

	"github.com/metap-org/metap/pkg/messaging/eventbus"
	"github.com/stretchr/testify/assert"
)

// Messages that are not for this consumer are acked without touching the management plane or Redis
// (nil ports would panic if they were used).
func TestRecordChangedIgnoresWhatDoesNotShapeTheEdge(t *testing.T) {
	h := handler{}
	for name, msg := range map[string]eventbus.Message{
		"another entity":     {RoutingKey: "waf.scan_jobs.record.updated", Payload: []byte(`{}`)},
		"not a record event": {RoutingKey: "waf.zones.workflow.transitioned", Payload: []byte(`{}`)},
		"no zone to resolve": {RoutingKey: "waf.firewall_rules.record.deleted", Payload: []byte(`{}`)},
	} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, h.recordChanged(context.Background(), msg))
		})
	}
}
