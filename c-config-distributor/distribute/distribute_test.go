package distribute

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/ruleset"
)

// What Redis holds after each call is distribute_redis_test.go (integration).
func TestAnUnreachableRedisIsReported(t *testing.T) {
	_, err := Connect("not a url")
	assert.ErrorContains(t, err, "opening redis")

	d, err := Connect("redis://127.0.0.1:1?max_retries=-1&dial_timeout=100ms")
	require.NoError(t, err)
	ctx := context.Background()
	assert.ErrorContains(t, d.Ping(ctx), "redis ping")
	assert.ErrorContains(
		t,
		d.Publish(ctx, ruleset.CompiledZone{Hostname: "a.test"}),
		"writing compiled zone",
	)
	assert.ErrorContains(t, d.Unpublish(ctx, "a.test"), "removing zone")
	_, err = d.PublishedHostnames(ctx)
	assert.ErrorContains(t, err, "reading zone index")
	_, err = d.BumpEpoch(ctx)
	assert.ErrorContains(t, err, "bumping epoch")
	assert.ErrorContains(t, d.SaveNode(ctx, NodeStatus{NodeID: "a"}), "writing node status")
	_, err = d.LiveNodes(ctx)
	assert.ErrorContains(t, err, "listing node statuses")
}

func TestAZoneThatCannotBeSerialisedIsNotWritten(t *testing.T) {
	d, err := Connect("redis://127.0.0.1:1")
	require.NoError(t, err)

	err = d.Publish(context.Background(), ruleset.CompiledZone{
		Rules: []ruleset.CompiledRule{{MatchExpr: ruleset.MatchExpr{Kind: "unknown"}}},
	})

	assert.ErrorContains(t, err, "serializing")
}

func TestNodeReportsThatCannotBeReadCountAsSilent(t *testing.T) {
	assert.Equal(t, []NodeStatus{{NodeID: "a", Zones: map[string]int64{"z": 1}}}, decodeNodes([]any{
		`{"nodeId":"a","zones":{"z":1}}`,
		nil,
		"{",
	}))
}
