// Layer: APP · ports. What the routes call.

package rollback

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
)

// API is what the routes call.
type API interface {
	Rollback(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (Result, error)
}

var _ API = Service{}
