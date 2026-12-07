// Layer: APP · policy. The reports over a zone's policy, as one value the zone service takes.

package policy

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/billing"
)

// Reports reads policy through records; plans may be nil (no limits).
type Reports struct {
	Records action.Backend
	Plans   billing.PlanLookup
}

func (r Reports) Validate(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
) (ValidationReport, error) {
	return Validate(ctx, r.Records, zoneID, who)
}

func (r Reports) SyncConfigState(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
) (map[string]any, error) {
	return SyncConfigState(ctx, r.Records, who, zoneID)
}

func (r Reports) Export(
	ctx context.Context,
	who *permission.RequestContext,
) (ExportDocument, error) {
	return Export(ctx, r.Records, who)
}

func (r Reports) Usage(
	ctx context.Context,
	who *permission.RequestContext,
	in UsageIn,
) (UsageView, error) {
	return Usage(ctx, r.Records, r.Plans, who, in)
}
