// Layer: APP · ports. What the routes call.

package rollback

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/versions"
)

// API is what the routes call.
type API interface {
	Rollback(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (versions.RollbackResult, error)
}
