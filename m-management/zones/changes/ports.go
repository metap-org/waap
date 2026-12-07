// Layer: APP · ports. What the routes call.

package changes

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
)

// API is the life of a change request, as the routes call it.
type API interface {
	Propose(
		ctx context.Context,
		who *permission.RequestContext,
		zoneID uuid.UUID,
		in ProposeInput,
	) (Outcome, error)
	ProposeGlobal(
		ctx context.Context,
		who *permission.RequestContext,
		in ProposeInput,
	) (Outcome, error)
	Revise(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in ReviseInput,
	) (Outcome, error)
	Submit(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (Outcome, error)
	Approve(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in DecideInput,
	) (Outcome, error)
	Reject(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in DecideInput,
	) (Status, error)
	Cancel(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (Status, error)
}
