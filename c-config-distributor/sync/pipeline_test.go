package sync_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ports/portsmock"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/c-config-distributor/sync"
	"github.com/metap-org/waap/model"
)

var down = errors.New("down")

func record(id string, fields map[string]any) management.Record {
	data := map[string]json.RawMessage{}
	for k, v := range fields {
		data[k], _ = json.Marshal(v)
	}
	return management.Record{
		ID:   id,
		Data: data,
	}
}

func zone(fields map[string]any) *management.Record {
	z := record("z1", fields)
	return &z
}

func block(id, ip string) management.Record {
	return record(id, map[string]any{"type": "blacklist", "value": ip})
}

func TestAnIncrementalPublishCarriesTheGlobalEntries(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").
		Return(zone(map[string]any{"status": "active", "hostname": "a.test"}), nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).
		Return([]management.Record{record("global-rule", nil)}, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).
		Return([]management.Record{block("global-ip", "10.0.0.2")}, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().RulesFor(mock.Anything, "z1").
		Return([]management.Record{record("own-rule", nil)}, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").
		Return([]management.Record{block("own-ip", "10.0.0.1")}, nil)
	var published []string
	sink.EXPECT().Publish(mock.Anything, mock.Anything).
		Run(func(_ context.Context, z ruleset.CompiledZone) {
			for _, r := range z.Rules {
				published = append(published, r.ID)
			}
		}).Return(nil)

	require.NoError(t, sync.Zone(context.Background(), src, sink, "z1", "t1", nil, nil))

	assert.ElementsMatch(t, []string{"own-ip", "global-ip", "own-rule", "global-rule"}, published)
}

// Each read can fail on its own; nothing is published from a partial answer.
func TestAnyFailedReadPublishesNothing(t *testing.T) {
	for failing := range 5 {
		src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
		at := func(i int) error {
			if i == failing {
				return down
			}
			return nil
		}
		src.EXPECT().Zone(mock.Anything, "z1").
			Return(zone(map[string]any{"status": "active", "hostname": "a.test"}), nil)
		src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, at(0))
		src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, at(1)).Maybe()
		src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
		src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, at(2)).Maybe()
		src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, at(3)).Maybe()
		src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, at(4)).Maybe()

		err := sync.Zone(context.Background(), src, sink, "z1", "t1", nil, nil)

		assert.ErrorIs(t, err, down, "read %d", failing)
	}

	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").Return(nil, down)
	assert.ErrorIs(t, sync.Zone(context.Background(), src, sink, "z1", "t1", nil, nil), down)
}

func TestAZoneWithoutAHostname(t *testing.T) {
	old := "old.test"

	t.Run("not publishable: the last known hostname is removed", func(t *testing.T) {
		src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
		src.EXPECT().Zone(mock.Anything, "z1").
			Return(zone(map[string]any{"status": "pending"}), nil)
		sink.EXPECT().Unpublish(mock.Anything, old).Return(nil)

		require.NoError(t, sync.Zone(context.Background(), src, sink, "z1", "t1", &old, nil))
		require.NoError(t, sync.Zone(context.Background(), src, sink, "z1", "t1", nil, nil))
	})

	t.Run("publishable: nothing can be compiled", func(t *testing.T) {
		src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
		src.EXPECT().Zone(mock.Anything, "z1").Return(zone(map[string]any{"status": "active"}), nil)
		src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
		src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
		src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
		src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
		src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, nil)
		src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)

		require.NoError(t, sync.Zone(context.Background(), src, sink, "z1", "t1", nil, nil))
	})
}

func TestARenameThatCannotRemoveTheOldNameDoesNotPublish(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	old := "old.test"
	src.EXPECT().Zone(mock.Anything, "z1").
		Return(zone(map[string]any{"status": "active", "hostname": "new.test"}), nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)
	sink.EXPECT().Unpublish(mock.Anything, old).Return(down)

	assert.ErrorIs(t, sync.Zone(context.Background(), src, sink, "z1", "t1", &old, nil), down)
}

func TestWhichZoneAnEventIsAbout(t *testing.T) {
	cases := []struct {
		entity, payload, want string
	}{
		{model.Zones, `{"recordId":"z1"}`, "z1"},
		{model.Zones, `{}`, ""},
		{model.FirewallRules, `{"data":{"zoneId":"z2"}}`, "z2"},
		{model.DdosPolicies, `{"data":{}}`, ""},
		{model.IPAccessLists, `{"data":{"zoneId":null}}`, ""},
		{model.IPAccessLists, `{"data":{"zoneId":3}}`, ""},
		{"waf.incidents", `{"recordId":"i1"}`, ""},
		{model.Zones, `not json`, ""},
	}
	for _, c := range cases {
		got, ok := sync.ZoneIDFromEvent(c.entity, json.RawMessage(c.payload))
		assert.Equal(t, c.want, got, c.payload)
		assert.Equal(t, c.want != "", ok, c.payload)
	}
}

func TestTheHostnameAnEventCarries(t *testing.T) {
	got, ok := sync.HostnameFromEvent(json.RawMessage(`{"data":{"hostname":"a.test"}}`))
	assert.True(t, ok)
	assert.Equal(t, "a.test", got)
	for _, payload := range []string{`not json`, `{}`, `{"data":{"hostname":3}}`} {
		_, ok := sync.HostnameFromEvent(json.RawMessage(payload))
		assert.False(t, ok, payload)
	}
}
