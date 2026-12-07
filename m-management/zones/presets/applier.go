// Layer: APP · presets. Applying a preset, as one value the zone service takes.

package presets

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
)

// Applier writes presets through the guarded backend, like a person's own edits. The backend is
// asked for at each use, because it is built from the zone service that holds this.
type Applier struct {
	State   *web.State
	Guarded func(*web.State) *guard.Backend
}

func (a Applier) Apply(
	ctx context.Context,
	zoneID uuid.UUID,
	key string,
	who *permission.RequestContext,
) (Result, error) {
	return Apply(ctx, a.Guarded(a.State), zoneID, key, who)
}
