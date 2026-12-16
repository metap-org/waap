package subscribe

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/metap/pkg/messaging/eventbus"
	"github.com/metap-org/metap/pkg/messaging/events"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
	"github.com/metap-org/waap/model"
)

func message(entity, payload string) eventbus.Message {
	return eventbus.Message{
		RoutingKey: events.RecordPattern(entity, "updated"),
		Payload:    []byte(payload),
	}
}

func TestAChangeRecompilesItsZone(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	h := handler{
		source: src,
		sink:   sink,
	}
	src.EXPECT().Zone(mock.Anything, "z1").Return(nil, nil)
	sink.EXPECT().Unpublish(mock.Anything, "a.test").Return(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // shutting down must not abort the work already started

	err := h.recordChanged(
		ctx,
		message(model.Zones, `{"recordId":"z1","data":{"hostname":"a.test"}}`),
	)

	require.NoError(t, err)
}

func TestAnEventWithoutAZoneIsAcked(t *testing.T) {
	h := handler{
		source: portsmock.NewConfigSource(t),
		sink:   portsmock.NewRuleSink(t),
	}

	assert.NoError(t, h.recordChanged(context.Background(), message(model.FirewallRules, `{}`)))
}

func TestRunEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := Run(
		ctx,
		"amqp://127.0.0.1:1",
		"q",
		portsmock.NewConfigSource(t),
		portsmock.NewRuleSink(t),
		nil,
	)

	assert.NoError(t, err)
}
