package sync_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/c-config-distributor/sync"
)

// source answers one zone with one rule of its own, whatever the rule's name is now.
func source(t *testing.T, ruleName string) *portsmock.ConfigSource {
	src := portsmock.NewConfigSource(t)
	z := record("z1", map[string]any{"status": "active", "hostname": "a.test"})
	z.Version = 3
	z.All = map[string]json.RawMessage{
		"hostname": json.RawMessage(`"a.test"`),
		"note":     json.RawMessage(`"x"`),
	}
	src.EXPECT().Zone(mock.Anything, "z1").Return(&z, nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().
		RulesFor(mock.Anything, "z1").
		Return([]management.Record{record("r1", map[string]any{
			"name":     ruleName,
			"action":   "block",
			"enabled":  true,
			"priority": 1,
			"match":    map[string]any{"field": "path", "op": "eq", "value": "/x"},
		})}, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)
	return src
}

func TestAVersionIsRecordedOncePerContent(t *testing.T) {
	sink, versions := portsmock.NewRuleSink(t), portsmock.NewVersionSink(t)
	sink.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
	var got []management.PublishedVersion
	versions.EXPECT().RecordVersion(mock.Anything, mock.Anything).
		Run(func(_ context.Context, v management.PublishedVersion) { got = append(got, v) }).
		Return(nil)
	recorder := sync.NewRecorder(versions)

	for range 2 { // a resync publishing the same content records nothing new
		require.NoError(t, sync.Zone(context.Background(), source(t, "a"), sink, "z1", "t1", nil,
			recorder))
	}
	require.NoError(t, sync.Zone(context.Background(), source(t, "b"), sink, "z1", "t1", nil,
		recorder))

	require.Len(t, got, 2)
	assert.NotEqual(t, got[0].ContentVersion, got[1].ContentVersion)
	compiled := got[0].Compiled.(ruleset.CompiledZone)
	assert.Equal(t, got[0].ContentVersion, compiled.ConfigVersion, "the version the edge compares")
	sources := got[0].Sources.(sync.Sources)
	assert.Equal(t, int32(3), sources.Zone.Version)
	assert.Contains(
		t,
		sources.Zone.Data,
		"note",
		"every field of the record, not only the compiled ones",
	)
	require.Len(t, sources.FirewallRules, 1)
	assert.Equal(t, "r1", sources.FirewallRules[0].ID)
	assert.Contains(
		t,
		sources.FirewallRules[0].Data,
		"name",
		"a record read without All keeps Data",
	)
}

// A version that could not be recorded is recorded at the zone's next publish.
func TestAVersionNotRecordedIsTriedAgain(t *testing.T) {
	sink, versions := portsmock.NewRuleSink(t), portsmock.NewVersionSink(t)
	sink.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
	versions.EXPECT().RecordVersion(mock.Anything, mock.Anything).Return(down).Once()
	versions.EXPECT().RecordVersion(mock.Anything, mock.Anything).Return(nil).Once()
	recorder := sync.NewRecorder(versions)
	for range 3 {
		require.NoError(t, sync.Zone(context.Background(), source(t, "a"), sink, "z1", "t1", nil,
			recorder), "a failed record never fails the publish")
	}
}

func TestANilRecorderRecordsNothing(t *testing.T) {
	var recorder *sync.Recorder
	recorder.Published(context.Background(), sync.Sources{}, ruleset.CompiledZone{})
}

// A rule-set that did not reach Redis is not a version.
func TestAFailedPublishRecordsNoVersion(t *testing.T) {
	sink, versions := portsmock.NewRuleSink(t), portsmock.NewVersionSink(t)
	sink.EXPECT().Publish(mock.Anything, mock.Anything).Return(down)
	err := sync.Zone(context.Background(), source(t, "a"), sink, "z1", "t1", nil,
		sync.NewRecorder(versions))
	assert.ErrorIs(t, err, down)
}

// The edge gets the zone's origin key; the config version keeps neither the key nor the slots'
// keys among the zone's sources (ADR-0051).
func TestAnOriginKeyReachesTheEdgeButNotTheVersion(t *testing.T) {
	src := portsmock.NewConfigSource(t)
	z := record("z1", map[string]any{
		"status":        "active",
		"hostname":      "a.test",
		"originKeySlot": "a",
		"originKeyA":    "secret-a",
	})
	z.All = map[string]json.RawMessage{
		"hostname":      json.RawMessage(`"a.test"`),
		"originKeyA":    json.RawMessage(`"secret-a"`),
		"originKeyB":    json.RawMessage(`"secret-b"`),
		"originKeySlot": json.RawMessage(`"a"`),
	}
	src.EXPECT().Zone(mock.Anything, "z1").Return(&z, nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)
	sink, versions := portsmock.NewRuleSink(t), portsmock.NewVersionSink(t)
	var published ruleset.CompiledZone
	sink.EXPECT().Publish(mock.Anything, mock.Anything).
		Run(func(_ context.Context, z ruleset.CompiledZone) { published = z }).
		Return(nil)
	var got management.PublishedVersion
	versions.EXPECT().RecordVersion(mock.Anything, mock.Anything).
		Run(func(_ context.Context, v management.PublishedVersion) { got = v }).
		Return(nil)

	require.NoError(t, sync.Zone(context.Background(), src, sink, "z1", "t1", nil,
		sync.NewRecorder(versions)))

	assert.Equal(t, "secret-a", published.OriginAuth)
	assert.Empty(t, got.Compiled.(ruleset.CompiledZone).OriginAuth)
	zone := got.Sources.(sync.Sources).Zone.Data
	assert.NotContains(t, zone, "originKeyA")
	assert.NotContains(t, zone, "originKeyB")
	assert.Contains(t, zone, "originKeySlot")
	assert.Contains(t, z.All, "originKeyA", "the record read is not changed")
}
