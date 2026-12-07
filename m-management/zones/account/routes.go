// The HTTP side of waf.accounts: records only.

package account

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes serves accounts. Record writes go to the record backend REST serves, which main guards with
// this package's Service (zones.GuardedWith).
func Routes(r *web.Router, state *web.State) {
	web.RecordRoutes(web.Authenticated(r, state), state, model.Accounts)
}
