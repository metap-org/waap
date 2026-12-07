// Layer: APP · ports. What the rule service needs from other modules.

package rule

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/versions"
)

// Guards is what a rule write is checked against (guard.RuleChecks).
type Guards interface {
	WithinQuota(
		ctx context.Context,
		entity string,
		data action.Object,
		who *permission.RequestContext,
		write func(context.Context) error,
	) error
	ChangeControl(
		ctx context.Context,
		zoneID uuid.UUID,
		who *permission.RequestContext,
	) (string, error)
}

// History is a zone's policy history (versions.History).
type History interface {
	Baseline(ctx context.Context, zoneID uuid.UUID, who *permission.RequestContext)
	Changed(
		ctx context.Context,
		zoneID uuid.UUID,
		who *permission.RequestContext,
		verb, entity string,
	)
	Current(
		ctx context.Context,
		zoneID uuid.UUID,
		who *permission.RequestContext,
	) (versions.Snapshot, error)
	Since(
		ctx context.Context,
		zoneID uuid.UUID,
		since time.Time,
		who *permission.RequestContext,
	) ([]versions.Snapshot, error)
}
