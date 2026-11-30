// Layer: APP · wiring. Reads configuration and plugs the app's pieces into metap's app.Options; no business rules.

package billing

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/web"
)

// RegisterActions registers the declared actions of this service's entities.
func RegisterActions(cfg Config) func(*web.State, *crud.ActionRegistry) error {
	return func(state *web.State, reg *crud.ActionRegistry) error {
		// Reads and writes through the service's own backend, as these actions always did.
		deps := state.ActionDeps()
		deps.Records = state.Crud
		for _, x := range []action.Action{
			RequestPlan(cfg, state),
			MyPlanRequests(cfg, state),
			DecidePlan(cfg, state),
		} {
			if err := x.Register(reg, deps); err != nil {
				return err
			}
		}
		return nil
	}
}
