// Layer: APP · routes. The two staged enforcement actions on waf.zones.

package enforcement

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/model"
)

// API is what the routes call.
type API interface {
	Readiness(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (Readiness, error)
	Enable(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in EnableInput,
	) (EnableResult, error)
}

var _ API = Service{}

// Routes serves the actions. traffic says how many requests a zone served; nil leaves it out. The report reads through the record backend REST serves (it holds the
// events, with request data hidden as for any read); enabling writes through the change request
// service, over the guarded backend.
func Routes(guarded func(*web.State) action.Backend, traffic func(*web.State) Traffic) web.Mount {
	return func(r *web.Router, state *web.State) {
		var t Traffic
		if traffic != nil {
			t = traffic(state)
		}
		Mount(r, state, Service{
			Records: state.RecordBackend(),
			Traffic: t,
			Changes: changes.Service{
				Records:     state.BaseRecords(),
				Policy:      guarded(state),
				Permissions: state.Permissions,
				Locks:       state.Locks(),
				Sink:        state.Sink(),
			},
		})
	}
}

// Mount routes the actions over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, api API) {
	authed := web.Authenticated(r, state)
	may := func(name string) *web.Router {
		return authed.Group(web.CanRunAction(state, model.Zones, name))
	}
	may(model.ActionReadiness).
		Post("/api/waf.zones/{id}/actions/enforcementReadiness", web.RecordAction(api.Readiness))
	may(model.ActionEnableEnforcement).
		Post("/api/waf.zones/{id}/actions/enableEnforcement", web.RecordActionWith(api.Enable))
}
