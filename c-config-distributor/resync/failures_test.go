package resync_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
	"github.com/metap-org/waap/c-config-distributor/resync"
)

var down = errors.New("down")

func zone(fields map[string]any) management.Record {
	data := map[string]json.RawMessage{}
	for k, v := range fields {
		data[k], _ = json.Marshal(v)
	}
	return management.Record{
		ID:   "z1",
		Data: data,
	}
}

// A sweep stops at the first failure: removing "orphans" or bumping the epoch after a partial read
// would take live zones off the edge.
func TestASweepStopsAtTheFirstFailure(t *testing.T) {
	for failing := range 10 {
		src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
		at := func(i int) error {
			if i == failing {
				return down
			}
			return nil
		}
		src.EXPECT().AllZones(mock.Anything).Return([]management.Record{
			zone(map[string]any{"status": "active", "hostname": "a.test"}),
		}, at(0))
		src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, at(1)).Maybe()
		src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, at(2)).Maybe()
		src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
		src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, at(3)).Maybe()
		src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, at(4)).Maybe()
		src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, at(5)).Maybe()
		sink.EXPECT().Publish(mock.Anything, mock.Anything).Return(at(6)).Maybe()
		sink.EXPECT().PublishedHostnames(mock.Anything).
			Return([]string{"gone.test"}, at(7)).Maybe()
		sink.EXPECT().Unpublish(mock.Anything, "gone.test").Return(at(8)).Maybe()
		sink.EXPECT().BumpEpoch(mock.Anything).Return(1, at(9)).Maybe()

		assert.ErrorIs(
			t,
			resync.RunOnce(context.Background(), src, sink, nil),
			down,
			"step %d",
			failing,
		)
	}
}

func TestAZoneThatCannotBeNamedIsSkipped(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().AllZones(mock.Anything).
		Return([]management.Record{zone(map[string]any{"status": "active"})}, nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	sink.EXPECT().PublishedHostnames(mock.Anything).Return(nil, nil)
	sink.EXPECT().BumpEpoch(mock.Anything).Return(1, nil)

	assert.NoError(t, resync.RunOnce(context.Background(), src, sink, nil))
}

func TestTheLoopKeepsSweepingAfterAFailureUntilShutdown(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	synctest.Test(t, func(t *testing.T) {
		src.EXPECT().AllZones(mock.Anything).Return(nil, down).Times(2)
		stop, done := make(chan struct{}), make(chan struct{})

		go func() {
			defer close(done)
			resync.RunLoop(context.Background(), src, sink, nil, time.Minute, stop)
		}()
		time.Sleep(2*time.Minute + time.Second)
		close(stop)
		<-done
	})
}
