// Layer: APP · ports. What scanning needs from outside it, and what its routes call.

package scanning

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Scanner takes a queued job and answers with an HTTP status (Config.Scanner).
type Scanner interface {
	Dispatch(ctx context.Context, job action.Record) (status int, err error)
}

// API is what the routes call.
type API interface {
	Run(ctx context.Context, who *permission.RequestContext, id uuid.UUID) (ScanRun, error)
	SubmitFindings(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in FindingsInput,
	) (Submitted, error)
}
