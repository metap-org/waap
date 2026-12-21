// Layer: APP · config. Reads the environment once, in cmd/; the sweep limits.

package alerting

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/auth/jwks"
	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/metap-org/waap/model"
)

// Default correlation window/threshold — the settled v1 rule. Overridable per request only so an
// operator can re-run a wider sweep by hand; the scheduled call uses the defaults.
const (
	defaultWindowMinutes = 15
	defaultThreshold     = 5
	// The window a caller may ask for, in minutes.
	minWindowMinutes = 1
	maxWindowMinutes = 24 * 60
	// How many recent events one correlation pass reads. Bounded on purpose: this is a periodic
	// sweep, not a backfill, and an unbounded read of the highest-volume entity in the product is
	// the last thing this service should do on a timer.
	eventScanLimit = 200
)

// deliveryTimeout bounds one alert delivery (webhook or similar) so a slow endpoint cannot stall a sweep.
const deliveryTimeout = 10 * time.Second

// testAlertsPerHour is how many test alerts one policy may send in an hour; the button would
// otherwise be a way to make this server mail one address without end.
const testAlertsPerHour = 5

// recordScanLimit is how many incidents or alert policies one sweep reads.
const recordScanLimit = 50

// Config is what the alerting domain reads from its environment, once, in cmd/.
type Config struct {
	// AnalyticsURL is the Analytics plane's query API, where security events are read from.
	AnalyticsURL string
	// AllowPrivateTargets lets a webhook reach private addresses and use http (dev only, see notify.go).
	AllowPrivateTargets bool
	// EmailDomains are the domains an alert email may go to (ALERT_EMAIL_DOMAINS, comma separated,
	// lower case). Empty allows every address: a policy's author picks the recipient, so a server
	// with real SMTP sets this.
	EmailDomains []string
	// Mail sends the email channel: the service's own mailer (SMTP_*), set by NewService.
	Mail Mailer
}

// LoadConfig reads the settings: the environment, then the config file (CONFIG_FILE), then the default.
func LoadConfig() Config {
	return Config{
		AnalyticsURL:        env.String("ANALYTICS_URL", "http://localhost:3030"),
		AllowPrivateTargets: env.String("ALLOW_PRIVATE_TARGETS", "") == "true",
		EmailDomains:        domains(env.String("ALERT_EMAIL_DOMAINS", "")),
	}
}

// domains is a comma separated list as lower case names, blanks dropped.
func domains(list string) []string {
	var out []string
	for _, d := range strings.Split(list, ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// events reads the Analytics plane, signing each read with this service's key.
func (c Config) events(signer *jwks.TokenSigner) analytics.Sweeps {
	return analytics.Sweeps{
		Client: analytics.NewClient(c.AnalyticsURL),
		Tokens: &analytics.ReadTokens{
			Signer: signer,
			Tenant: uuid.MustParse(model.SingleTenantID),
		},
		Limit: eventScanLimit,
	}
}
