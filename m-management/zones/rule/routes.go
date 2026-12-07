// The HTTP side of rules (firewall rules, DDoS policies, IP lists): records only.

package rule

import "github.com/metap-org/metap/pkg/web"

// Routes serves the records of every entity in Entities. Writes go to the record backend REST
// serves, which main guards with this package's Service (zones.GuardedWith).
func Routes(r *web.Router, state *web.State) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	for _, entity := range Entities {
		web.RecordRoutes(authed, state, entity)
	}
}
