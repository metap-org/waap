// Layer: APP · routes. The endpoints of waf.zone_groups.

package zonegroup

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes serves zone groups. Writes go to the record backend REST serves, which main guards with this
// package's Service (zones.GuardedWith).
func Routes(r *web.Router, state *web.State) {
	web.RecordRoutes(web.Authenticated(r, state), state, model.ZoneGroups)
}
