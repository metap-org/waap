//go:build integration

package distribute

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/ruleset"
)

// Needs a real Redis or DragonflyDB (`docker compose up -d dragonfly` in ../metap). Uses database 15
// and empties it.
func TestPublishAndUnpublishKeepTheIndexAndTheKeysTogether(t *testing.T) {
	url := os.Getenv("WAAP_TEST_REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379/15"
	}
	d, err := Connect(url)
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, d.Ping(ctx), "Redis is required")
	require.NoError(t, d.client.FlushDB(ctx).Err())
	t.Cleanup(func() { d.client.FlushDB(ctx) })

	zone := ruleset.CompiledZone{Hostname: "a.test"}
	require.NoError(t, d.Publish(ctx, zone))
	version, err := d.client.Get(ctx, ruleset.ZoneVersionKey("a.test")).Int64()
	require.NoError(t, err)
	assert.Equal(t, ruleset.ContentVersion(zone), version)
	assert.Contains(t, d.client.Get(ctx, ruleset.ZoneKey("a.test")).Val(), `"hostname":"a.test"`)
	hosts, err := d.PublishedHostnames(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.test"}, hosts)

	require.NoError(t, d.Unpublish(ctx, "a.test"))
	hosts, err = d.PublishedHostnames(ctx)
	require.NoError(t, err)
	assert.Empty(t, hosts)
	assert.Zero(t, d.client.Exists(
		ctx,
		ruleset.ZoneKey("a.test"),
		ruleset.ZoneVersionKey("a.test"),
	).Val())

	first, err := d.BumpEpoch(ctx)
	require.NoError(t, err)
	second, err := d.BumpEpoch(ctx)
	require.NoError(t, err)
	assert.Equal(t, first+1, second)
}

func TestNodeStatusesAreKeptPerNodeWithATimeToLive(t *testing.T) {
	url := os.Getenv("WAAP_TEST_REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379/15"
	}
	d, err := Connect(url)
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, d.Ping(ctx), "Redis is required")
	require.NoError(t, d.client.FlushDB(ctx).Err())
	t.Cleanup(func() { d.client.FlushDB(ctx) })

	none, err := d.LiveNodes(ctx)
	require.NoError(t, err)
	assert.Empty(t, none)

	require.NoError(t, d.SaveNode(ctx, NodeStatus{NodeID: "a", Zones: map[string]int64{"z": 1}}))
	require.NoError(t, d.SaveNode(ctx, NodeStatus{NodeID: "a", Zones: map[string]int64{"z": 2}}))
	require.NoError(t, d.SaveNode(ctx, NodeStatus{NodeID: "b", Zones: map[string]int64{}}))
	require.NoError(t, d.client.Set(ctx, nodeKeyPrefix+"broken", "{", 0).Err())

	live, err := d.LiveNodes(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []NodeStatus{
		{NodeID: "a", Zones: map[string]int64{"z": 2}},
		{NodeID: "b", Zones: map[string]int64{}},
	}, live, "the newest report per node; one that cannot be read counts as silent")
	ttl, err := d.client.TTL(ctx, nodeKeyPrefix+"a").Result()
	require.NoError(t, err)
	assert.InDelta(t, NodeTTL.Seconds(), ttl.Seconds(), 2)
}
