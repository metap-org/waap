// Package subscribe is the incremental path: RabbitMQ outbox events -> recompile the affected zone.
//
// It is laid out like an HTTP service: routes.go says which messages go where (this file),
// handler.go reads one message and calls the service (sync.Zone), and returns an error that
// eventbus.Handle turns into ack, drop or requeue. The periodic full resync is the backstop for
// everything this path skips or loses.
package subscribe

import (
	"context"

	"github.com/metap-org/metap/pkg/messaging/eventbus"
	"github.com/metap-org/metap/pkg/messaging/events"
	"github.com/metap-org/waap/c-config-distributor/ports"
	"github.com/metap-org/waap/c-config-distributor/sync"
	"github.com/metap-org/waap/model"
)

// watched lists entities whose changes can alter what the edge should do. waf.scan_*,
// waf.incidents, waf.alert_* flow through the same exchange and are deliberately ignored: none of
// them affects request handling.
var watched = map[string]bool{
	model.Zones:         true,
	model.DdosPolicies:  true,
	model.FirewallRules: true,
	model.IPAccessLists: true,
}

// Run consumes every record event of the waf.* entities (one queue, the handler filters to the
// watched ones: a queue per entity would be three consumers for no gain) until ctx ends, reconnecting
// with backoff (eventbus.RunResilientConsumer).
func Run(
	ctx context.Context,
	amqpURL, queue string,
	source ports.ConfigSource,
	sink ports.RuleSink,
	versions *sync.Recorder,
) error {
	h := handler{
		source:   source,
		sink:     sink,
		versions: versions,
	}
	return eventbus.RunResilientConsumer(ctx, queue, events.RecordPattern("waf.*", ""), nil,
		func() (eventbus.EventBus, error) { return eventbus.ConnectRabbitEventBus(amqpURL) },
		eventbus.Handle(h.recordChanged),
	)
}
