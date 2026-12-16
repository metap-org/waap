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

// History is what a zone had: its records now, and what its config versions were compiled from
// (versions.ConfigHistory). The emergency channel reads it to refuse renewing a temporary rule.
type History interface {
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
