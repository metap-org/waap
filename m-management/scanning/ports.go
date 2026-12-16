// Layer: APP · ports. What scanning needs from outside it, and what its routes call.

package scanning

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// ScanRequest is what the scanner is handed: everything it needs, so it never reads management.
type ScanRequest struct {
	ScanJobID uuid.UUID `json:"scanJobId"`
	ZoneID    string    `json:"zoneId"`
	ScanType  string    `json:"scanType"`
	// Target is the zone's hostname, the one address the scanner may probe. Only a zone whose
	// ownership is verified is ever sent.
	Target       string `json:"target"`
	CallbackPath string `json:"callbackPath"`
}

// Scanner takes a queued job and answers with an HTTP status (Config.Scanner).
type Scanner interface {
	Dispatch(ctx context.Context, req ScanRequest) (status int, err error)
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
	ClaimFinding(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (action.Record, error)
}
