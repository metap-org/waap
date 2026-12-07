// Layer: APP · ports. What the routes call.

package billing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// API is the plan change actions, as the routes call them.
type API interface {
	RequestPlanChange(
		ctx context.Context,
		who *permission.RequestContext,
		accountID, planID, note string,
	) (action.Object, error)
	MyPlanRequests(
		ctx context.Context,
		who *permission.RequestContext,
		accountID string,
	) ([]map[string]any, error)
	DecidePlanChange(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		approve bool,
		note string,
		now time.Time,
	) (map[string]any, error)
}
