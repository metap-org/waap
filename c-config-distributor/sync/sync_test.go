package sync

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
	"github.com/metap-org/waap/model"
)

func record(id string, fields map[string]any) management.Record {
	data := map[string]json.RawMessage{}
	for k, v := range fields {
		b, _ := json.Marshal(v)
		data[k] = b
	}
	return management.Record{
		ID:   id,
		Data: data,
	}
}

func zone(status, hostname string) *management.Record {
	z := record("z1", map[string]any{
		"status":         status,
		"hostname":       hostname,
		"originAddress":  "http://origin",
		"protectionMode": "enforce",
		"configVersion":  3,
	})
	return &z
}

func strp(s string) *string { return &s }

func expectNoChildren(src *portsmock.ConfigSource) {
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
}

func TestActiveZoneIsCompiledAndPublished(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").Return(zone("active", "shop.example.com"), nil)
	expectNoChildren(src)
	sink.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(z ruleset.CompiledZone) bool {
		return z.Hostname == "shop.example.com" && z.TenantID == "t1" &&
			z.SchemaVersion == ruleset.RulesetSchemaVersion
	})).Return(nil)

	require.NoError(t, Zone(context.Background(), src, sink, "z1", "t1", nil, nil))
}

func TestDeletedZoneIsUnpublishedUnderItsLastKnownHostname(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").Return(nil, nil)
	sink.EXPECT().Unpublish(mock.Anything, "old.example.com").Return(nil)

	require.NoError(
		t,
		Zone(context.Background(), src, sink, "z1", "t1", strp("old.example.com"), nil),
	)
}

func TestDeletedZoneWithNoKnownHostnameIsLeftToResync(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").Return(nil, nil)

	require.NoError(
		t,
		Zone(context.Background(), src, sink, "z1", "t1", nil, nil),
	) // sink untouched
}

func TestUnpublishableZoneIsTakenOffTheEdge(t *testing.T) {
	for _, status := range []string{"pending", "suspended"} {
		t.Run(status, func(t *testing.T) {
			src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
			src.EXPECT().Zone(mock.Anything, "z1").Return(zone(status, "shop.example.com"), nil)
			sink.EXPECT().Unpublish(mock.Anything, "shop.example.com").Return(nil)

			require.NoError(t, Zone(context.Background(), src, sink, "z1", "t1", nil, nil))
		})
	}
}

func TestRemovedZoneIsTakenOffUnderTheHostnameItGaveUp(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	removed := zone("removed", "z1.removed.invalid")
	removed.Data["removedHostname"] = json.RawMessage(`"shop.example.com"`)
	src.EXPECT().Zone(mock.Anything, "z1").Return(removed, nil)
	sink.EXPECT().Unpublish(mock.Anything, "shop.example.com").Return(nil)

	require.NoError(
		t,
		Zone(context.Background(), src, sink, "z1", "t1", strp("z1.removed.invalid"), nil),
	)
}

func TestRenamedZoneUnpublishesTheOldHostnameBeforePublishingTheNewOne(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	src.EXPECT().Zone(mock.Anything, "z1").Return(zone("active", "new.example.com"), nil)
	expectNoChildren(src)
	unpublish := sink.EXPECT().Unpublish(mock.Anything, "old.example.com").Return(nil).Call
	sink.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(z ruleset.CompiledZone) bool {
		return z.Hostname == "new.example.com"
	})).Return(nil).NotBefore(unpublish)

	require.NoError(
		t,
		Zone(context.Background(), src, sink, "z1", "t1", strp("old.example.com"), nil),
	)
}

func TestADataPlaneErrorAbortsWithoutTouchingTheEdge(t *testing.T) {
	src, sink := portsmock.NewConfigSource(t), portsmock.NewRuleSink(t)
	boom := errors.New("management-plane down")
	src.EXPECT().Zone(mock.Anything, "z1").Return(zone("active", "shop.example.com"), nil)
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, nil).Maybe()
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, boom)

	err := Zone(context.Background(), src, sink, "z1", "t1", nil, nil)
	assert.ErrorIs(t, err, boom)
}

func TestAZoneBehindACDNGetsTheProvidersRanges(t *testing.T) {
	src := portsmock.NewConfigSource(t)
	z := record("z1", map[string]any{
		"status":         "active",
		"hostname":       "a.test",
		"clientIpSource": "cdn",
		"cdnProvider":    "cloudflare",
	})
	src.EXPECT().DdosPoliciesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().RulesFor(mock.Anything, "z1").Return(nil, nil)
	src.EXPECT().IPAccessListsFor(mock.Anything, "z1").Return(nil, nil)
	compiled, _, ok, err := Compile(context.Background(), src, z, "t1", Global{
		CDNPresets: map[string]model.CDNPreset{"cloudflare": {
			Name:   "cloudflare",
			Header: "CF-Connecting-IP",
			Ranges: []string{"173.245.48.0/20"},
		}},
	})
	require.NoError(t, err)
	require.True(t, ok)
	require.NotNil(t, compiled.ClientIP)
	assert.Equal(t, []string{"173.245.48.0/20"}, compiled.ClientIP.Trusted)
}

func TestTheCDNPresetsUnreadableStopTheSweep(t *testing.T) {
	src := portsmock.NewConfigSource(t)
	down := errors.New("management is down")
	src.EXPECT().GlobalRulesFor(mock.Anything).Return(nil, nil)
	src.EXPECT().GlobalIPAccessListsFor(mock.Anything).Return(nil, nil)
	src.EXPECT().CDNPresets(mock.Anything).Return(nil, down)
	_, err := ReadGlobal(context.Background(), src)
	assert.ErrorIs(t, err, down)
}
