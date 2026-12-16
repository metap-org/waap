// Layer: handler. One message in, one error out; no ack or nack here.

package subscribe

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/messaging/eventbus"
	"github.com/metap-org/metap/pkg/messaging/events"
	"github.com/metap-org/waap/c-config-distributor/ports"
	"github.com/metap-org/waap/c-config-distributor/sync"
)

type handler struct {
	source   ports.ConfigSource
	sink     ports.RuleSink
	versions *sync.Recorder
}

// recordChanged recompiles the zone a changed record belongs to.
//
//   - not a record event of a watched entity: nothing to do (nil, so it is acked);
//   - no zone can be told from the event (a delete carries no data): nil too, the periodic resync picks
//     the change up, better than requeueing forever a message that will never carry more;
//   - the management plane or Redis is unreachable: the error is returned and the message requeued;
//     the usual cause clears on its own, and the resync is the backstop if it does not.
func (h handler) recordChanged(ctx context.Context, msg eventbus.Message) error {
	topic := events.ParseTopic(msg.RoutingKey)
	if topic.Kind != events.KindRecord || !watched[topic.Entity] {
		return nil
	}
	var envelope struct {
		TenantID string `json:"tenantId"`
	}
	_ = json.Unmarshal(msg.Payload, &envelope)

	zoneID, ok := sync.ZoneIDFromEvent(topic.Entity, msg.Payload)
	if !ok {
		slog.Debug(
			"event carries no resolvable zone, leaving it to the next resync",
			standard.LogRoutingKey,
			msg.RoutingKey,
		)
		return nil
	}
	var knownHostname *string
	if hostname, has := sync.HostnameFromEvent(msg.Payload); has {
		knownHostname = &hostname
	}
	// The consumer's ctx only stops reconnect attempts on shutdown: it must not abort a compile that
	// is already running.
	return sync.Zone(
		context.WithoutCancel(ctx),
		h.source,
		h.sink,
		zoneID,
		envelope.TenantID,
		knownHostname,
		h.versions,
	)
}
