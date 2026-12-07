package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"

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
