// Layer: APP · guard. What the account service asks of the people who could approve a change.

package guard

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
)

// ApproverCounter says how many people could approve a change to an account's policy. accountID is
// uuid.Nil for an account that does not exist yet.
type ApproverCounter interface {
	CountApprovers(
		ctx context.Context,
		accountID uuid.UUID,
		rc *permission.RequestContext,
	) (int, error)
	// ApproverIDs is who they are: active people only.
	ApproverIDs(
		ctx context.Context,
		accountID uuid.UUID,
		rc *permission.RequestContext,
	) ([]uuid.UUID, error)
}
