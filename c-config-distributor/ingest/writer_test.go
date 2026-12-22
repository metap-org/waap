package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
)

func TestAFailedBatchIsDroppedAndTheWriterGoesOn(t *testing.T) {
	sink := portsmock.NewEventSink(t)
	queue := make(chan EdgeEvent, 3)
	for range 3 {
		queue <- EdgeEvent{ZoneID: "z1"}
	}
	close(queue)
	sink.EXPECT().WriteSecurityEvents(mock.Anything, mock.Anything).
		Return(0, errors.New("down")).Once()
	sink.EXPECT().WriteSecurityEvents(mock.Anything, mock.Anything).Return(0, nil).Once()

	// Returns once the queue is closed and drained: two batches of at most two.
	RunWriter(context.Background(), sink, queue, 2, make(chan struct{}))
}

func TestAClosedQueueEndsAHalfFullBatch(t *testing.T) {
	sink := portsmock.NewEventSink(t)
	queue := make(chan EdgeEvent, 1)
	queue <- EdgeEvent{ZoneID: "z1"}
	close(queue)
	sink.EXPECT().WriteSecurityEvents(mock.Anything, mock.Anything).Return(0, nil).Once()

	RunWriter(context.Background(), sink, queue, 10, make(chan struct{}))
}

func TestShutdownEndsAnIdleWriter(t *testing.T) {
	shutdown := make(chan struct{})
	close(shutdown)

	RunWriter(context.Background(), portsmock.NewEventSink(t), make(chan EdgeEvent), 10, shutdown)
}

// Whether the edge applied the action goes on to the Analytics plane when the edge says it; an
// older edge says nothing and the event carries nothing (ADR-0053).
func TestEnforcedGoesOnWhenTheEdgeSaysIt(t *testing.T) {
	sink := portsmock.NewEventSink(t)
	queue := make(chan EdgeEvent, 3)
	yes, no := true, false
	queue <- EdgeEvent{ZoneID: "z1", Enforced: &yes}
	queue <- EdgeEvent{ZoneID: "z1", Enforced: &no}
	queue <- EdgeEvent{ZoneID: "z1"}
	close(queue)
	var got []map[string]any
	sink.EXPECT().WriteSecurityEvents(mock.Anything, mock.Anything).
		Run(func(_ context.Context, events []map[string]any) { got = events }).
		Return(0, nil).Once()

	RunWriter(context.Background(), sink, queue, 10, make(chan struct{}))

	require.Len(t, got, 3)
	assert.Equal(t, true, got[0]["enforced"])
	assert.Equal(t, false, got[1]["enforced"])
	assert.NotContains(t, got[2], "enforced")
}
