// Layer: APP · ports. What the account service needs from outside.

package account

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
)

// Approvers counts who could approve a change in an account (package approvers).
type Approvers interface {
	CountApprovers(
		ctx context.Context,
		accountID uuid.UUID,
		rc *permission.RequestContext,
	) (int, error)
	ApproverIDs(
		ctx context.Context,
		accountID uuid.UUID,
		rc *permission.RequestContext,
	) ([]uuid.UUID, error)
}

// API is what the routes call: *Service.
type API interface {
	ApproverStatus(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (ApproverStatus, error)
}
