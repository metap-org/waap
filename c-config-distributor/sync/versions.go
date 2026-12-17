package sync

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	stdsync "sync"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ports"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/model"
)

// Sources is everything a zone's rule-set was compiled from, each record with its id, lock version
// and every field: the snapshot a config version keeps so a rollback can restore the records
// (docs/delivery/management/07-phien-ban-cau-hinh.md, D2).
type Sources struct {
	Zone                SourceRecord   `json:"zone"`
	DdosPolicies        []SourceRecord `json:"ddosPolicies"`
	FirewallRules       []SourceRecord `json:"firewallRules"`
	IPAccessLists       []SourceRecord `json:"ipAccessLists"`
	GlobalFirewallRules []SourceRecord `json:"globalFirewallRules"`
	GlobalIPAccessLists []SourceRecord `json:"globalIpAccessLists"`
}

// SourceRecord is one record of Sources.
type SourceRecord struct {
	ID      string                     `json:"id"`
	Version int32                      `json:"version"`
	Data    map[string]json.RawMessage `json:"data"`
}

// secretFields are kept out of a config version: everyone who may read the zone reads its versions
// (the origin lock keys, ADR-0051).
var secretFields = []string{model.FieldOriginKeyA, model.FieldOriginKeyB}

func sourceOf(r management.Record) SourceRecord {
	data := r.All
	if data == nil {
		data = r.Data
	}
	for _, field := range secretFields {
		if _, ok := data[field]; ok {
			data = maps.Clone(data)
			for _, f := range secretFields {
				delete(data, f)
			}
			break
		}
	}
	return SourceRecord{
		ID:      r.ID,
		Version: r.Version,
		Data:    data,
	}
}

func sourcesOf(records []management.Record) []SourceRecord {
	out := make([]SourceRecord, 0, len(records))
	for _, r := range records {
		out = append(out, sourceOf(r))
	}
	return out
}

// Recorder writes a config version each time a zone is published with content it has not recorded
// for that zone (D1, D3). It remembers the last content version it recorded per zone, so a resync
// that publishes the same rule-sets again costs management nothing; a version it could not record is
// tried again at the next publish of that zone (management answers the newest version when the
// content is the same, so a retry never duplicates one). A nil Recorder records nothing.
type Recorder struct {
	sink ports.VersionSink
	mu   stdsync.Mutex
	last map[string]int64
}

// NewRecorder records through sink.
func NewRecorder(sink ports.VersionSink) *Recorder {
	return &Recorder{
		sink: sink,
		last: map[string]int64{},
	}
}

// Published records the version of compiled, from sources, if it is new for the zone.
func (r *Recorder) Published(
	ctx context.Context,
	sources Sources,
	compiled ruleset.CompiledZone,
) {
	if r == nil {
		return
	}
	version := ruleset.ContentVersion(compiled)
	compiled.ConfigVersion = version
	// The key the edge sends is not kept in the version: its hint on the zone says which it was.
	compiled.OriginAuth = ""
	r.mu.Lock()
	seen := r.last[compiled.ZoneID] == version
	r.mu.Unlock()
	if seen {
		return
	}
	err := r.sink.RecordVersion(ctx, management.PublishedVersion{
		ZoneID:         compiled.ZoneID,
		ContentVersion: version,
		Sources:        sources,
		Compiled:       compiled,
	})
	if err != nil {
		// Not fatal: the rule-set is already on the edge. The next publish of the zone (at most one
		// resync away) tries again.
		slog.Warn("config version not recorded", "zone_id", compiled.ZoneID, standard.LogError, err)
		return
	}
	r.mu.Lock()
	r.last[compiled.ZoneID] = version
	r.mu.Unlock()
}
