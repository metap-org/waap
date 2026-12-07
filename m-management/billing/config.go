// Layer: APP · wiring. Reads configuration and plugs the app's pieces into metap's app.Options; no business rules.

package billing

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/env"
)

// Config is what the billing domain reads from its environment, once, in cmd/ (code standard 2.10).
type Config struct {
	// Enforce turns plan limits on. Off (the default) means nothing is limited.
	Enforce bool
}

// LoadConfig reads PLANS_ENFORCED (environment, then the config file).
func LoadConfig() Config { return Config{Enforce: env.Bool("PLANS_ENFORCED")} }

// PlanSource reads plans through backend; it is what the zones domain asks for an account's limits.
func (c Config) PlanSource(backend action.Backend) *PlanSource {
	return &PlanSource{
		Enforce: c.Enforce,
		Backend: backend,
	}
}
