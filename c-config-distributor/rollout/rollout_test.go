package rollout_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/distribute"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
	"github.com/metap-org/waap/c-config-distributor/rollout"
)

var at = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func node(id string, zones map[string]int64) distribute.NodeStatus {
	return distribute.NodeStatus{
		NodeID: id,
		Zones:  zones,
	}
}

// A version is marked once every live node runs it, with the number of nodes, and only once.
func TestAVersionOnEveryLiveNodeIsMarkedOnce(t *testing.T) {
	nodes := portsmock.NewNodeStore(t)
	marker := portsmock.NewRolloutSink(t)
	tracker := rollout.NewTracker(nodes, marker).WithClock(func() time.Time { return at })
	ctx := context.Background()

	nodes.EXPECT().LiveNodes(mock.Anything).Return([]distribute.NodeStatus{
		node("a", map[string]int64{"z1": 1, "z2": 5, "z3": 9}),
		node("b", map[string]int64{"z1": 1, "z2": 6}),
	}, nil).Times(2)
	marker.EXPECT().MarkRolledOut(mock.Anything, "z1", int64(1), 2, at).Return(true, nil).Once()

	require.NoError(t, tracker.Check(ctx), "z2 differs, z3 is missing on b")
	require.NoError(t, tracker.Check(ctx), "z1 is not marked twice")
}

// A version management has not recorded yet, or a mark that fails, is tried again.
func TestAMarkThatDidNotHappenIsTriedAgain(t *testing.T) {
	nodes := portsmock.NewNodeStore(t)
	marker := portsmock.NewRolloutSink(t)
	tracker := rollout.NewTracker(nodes, marker)
	ctx := context.Background()

	nodes.EXPECT().LiveNodes(mock.Anything).
		Return([]distribute.NodeStatus{node("a", map[string]int64{"z1": 1})}, nil)
	marker.EXPECT().MarkRolledOut(mock.Anything, "z1", int64(1), 1, mock.Anything).
		Return(false, nil).Once()
	marker.EXPECT().MarkRolledOut(mock.Anything, "z1", int64(1), 1, mock.Anything).
		Return(false, errors.New("down")).Once()
	marker.EXPECT().MarkRolledOut(mock.Anything, "z1", int64(1), 1, mock.Anything).
		Return(true, nil).Once()

	for range 4 {
		require.NoError(t, tracker.Check(ctx))
	}
}

func TestNoLiveNodeMarksNothing(t *testing.T) {
	nodes := portsmock.NewNodeStore(t)
	tracker := rollout.NewTracker(nodes, portsmock.NewRolloutSink(t))
	nodes.EXPECT().LiveNodes(mock.Anything).Return(nil, nil).Once()
	require.NoError(t, tracker.Check(context.Background()))

	nodes.EXPECT().LiveNodes(mock.Anything).Return(nil, errors.New("redis down")).Once()
	assert.Error(t, tracker.Check(context.Background()))
}

func TestRunChecksOnEveryTickUntilShutdown(t *testing.T) {
	nodes := portsmock.NewNodeStore(t)
	tracker := rollout.NewTracker(nodes, portsmock.NewRolloutSink(t))
	checked := make(chan struct{}, 10)
	nodes.EXPECT().LiveNodes(mock.Anything).RunAndReturn(
		func(context.Context) ([]distribute.NodeStatus, error) {
			checked <- struct{}{}
			return nil, errors.New("redis down")
		})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tracker.Run(context.Background(), time.Millisecond, stop)
	}()
	<-checked
	<-checked
	close(stop)
	<-done
}
