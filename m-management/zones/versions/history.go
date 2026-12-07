// Layer: APP · versions. A zone's policy history, as one value the rule service takes.

package versions

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// History reads and writes the versions through records.
type History struct{ Records action.Backend }

// Baseline keeps the state before a zone's first tracked change.
func (h History) Baseline(ctx context.Context, zoneID uuid.UUID, who *permission.RequestContext) {
	EnsureBaseline(ctx, h.Records, zoneID, who)
}

// Changed records a version after a write.
func (h History) Changed(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
	verb, entity string,
) {
	RecordChange(ctx, h.Records, zoneID, who, verb, entity)
}

// Current is the zone's policy as it stands.
func (h History) Current(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
) (Snapshot, error) {
	snap, _, err := ReadZoneState(ctx, h.Records, zoneID, who)
	return snap, err
}

// Since is the zone's earlier policies, newest first.
func (h History) Since(
	ctx context.Context,
	zoneID uuid.UUID,
	since time.Time,
	who *permission.RequestContext,
) ([]Snapshot, error) {
	return SnapshotsSince(ctx, h.Records, zoneID, since, who)
}
