// Layer: APP · ports. What alerting needs from outside it, and what its routes call.

package alerting

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Events is the recent security events, newest first (analytics.Sweeps).
type Events interface {
	Recent(
		ctx context.Context,
		who *permission.RequestContext,
		filters map[string]string,
		since time.Time,
	) ([]action.Record, error)
}

// Mailer sends one plain-text email; mail.Mailer is the implementation.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, to, subject, body string) error
}

// Sender delivers one alert to a policy's channels and says what happened (Config).
type Sender interface {
	Deliver(
		ctx context.Context,
		channels json.RawMessage,
		payload any,
	) (delivered bool, detail string)
}

// API is what the routes call.
type API interface {
	Correlate(
		ctx context.Context,
		who *permission.RequestContext,
		in CorrelateInput,
	) (Correlation, error)
	Evaluate(ctx context.Context, who *permission.RequestContext) (map[string]any, error)
	Test(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (map[string]any, error)
	Claim(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (action.Record, error)
}
