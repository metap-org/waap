// Layer: APP · ports. What counting approvers needs from outside.

package approvers

import (
	"context"

	"github.com/google/uuid"
)

// Directory is who the tenant's people are.
type Directory interface {
	// RolesHeld is each person's system-wide roles, plus those held in the account (unless nil).
	RolesHeld(ctx context.Context, tenant, accountID uuid.UUID) (map[uuid.UUID][]string, error)
	// CountActive counts those of ids who are active people, not service accounts.
	CountActive(ctx context.Context, tenant uuid.UUID, ids []uuid.UUID) (int, error)
}
