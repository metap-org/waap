// Package ports declares the two seams of the control-plane pipeline, so the compile/sync/resync
// logic is unit-testable without a live management-plane or Redis:
//
//	ConfigSource (management-plane REST, management.Client) -> compile -> RuleSink (Redis, distribute.Distributor)
//
// Mocks: ports/portsmock (mockery, `go generate ./ports/...`).
package ports

//go:generate go run github.com/vektra/mockery/v3@v3.8.1 --config ../.mockery.yml

import (
	"context"
	"github.com/metap-org/waap/model"
	"time"

	"github.com/metap-org/waap/c-config-distributor/analytics"
	"github.com/metap-org/waap/c-config-distributor/distribute"
	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
)

// ConfigSource reads the portal's source-of-truth config.
type ConfigSource interface {
	Zone(ctx context.Context, zoneID string) (*management.Record, error)
	AllZones(ctx context.Context) ([]management.Record, error)
	DdosPoliciesFor(ctx context.Context, zoneID string) ([]management.Record, error)
	RulesFor(ctx context.Context, zoneID string) ([]management.Record, error)
	GlobalRulesFor(ctx context.Context) ([]management.Record, error)
	IPAccessListsFor(ctx context.Context, zoneID string) ([]management.Record, error)
	GlobalIPAccessListsFor(ctx context.Context) ([]management.Record, error)
	// CDNPresets are the CDN providers' headers and ranges, by name (ADR-0054).
	CDNPresets(ctx context.Context) (map[string]model.CDNPreset, error)
}

// EventSink writes edge telemetry into the Analytics plane, one batch per call. It returns how
// many events the sink rejected as invalid (dropped, not retryable).
type EventSink interface {
	WriteSecurityEvents(ctx context.Context, events []map[string]any) (int, error)
}

// RuleSink is where compiled rule-sets are published for the edge to read.
type RuleSink interface {
	Publish(ctx context.Context, zone ruleset.CompiledZone) error
	Unpublish(ctx context.Context, hostname string) error
	PublishedHostnames(ctx context.Context) ([]string, error)
	BumpEpoch(ctx context.Context) (int64, error)
	Ping(ctx context.Context) error
}

// VersionSink records what was published for a zone (waf.config_versions).
type VersionSink interface {
	RecordVersion(ctx context.Context, version management.PublishedVersion) error
}

// NodeStore keeps what each edge node reports it runs (UC-47), each report for a limited time.
type NodeStore interface {
	SaveNode(ctx context.Context, status distribute.NodeStatus) error
	LiveNodes(ctx context.Context) ([]distribute.NodeStatus, error)
}

// RolloutSink records in management that every live edge node runs a zone's version. It answers
// false when management has no version with that content yet (the control plane records it
// after publishing, so the edge can be first).
type RolloutSink interface {
	MarkRolledOut(
		ctx context.Context,
		zoneID string,
		contentVersion int64,
		nodes int,
		at time.Time,
	) (bool, error)
}

// RequestSink adds each zone's request count to a day in the analytics plane (ADR-0053, D8), all
// of a batch or none of it.
type RequestSink interface {
	AddRequests(ctx context.Context, day time.Time, counts map[string]int64) error
}

// ReportSink records a blocked visitor's report of a mistaken block (management, UC-61).
type ReportSink interface {
	RecordFalsePositive(ctx context.Context, report management.FalsePositive) error
}

var (
	_ ConfigSource = (*management.Client)(nil)
	_ ReportSink   = (*management.Client)(nil)
	_ VersionSink  = (*management.Client)(nil)
	_ RolloutSink  = (*management.Client)(nil)
	_ NodeStore    = (*distribute.Distributor)(nil)
	_ EventSink    = (*analytics.Client)(nil)
	_ RequestSink  = (*analytics.Client)(nil)
	_ RuleSink     = (*distribute.Distributor)(nil)
)
