// Layer: APP · ports. What the domain service needs from other modules, and what its routes need
// from it.

package domain

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Guards is what a domain write is checked against (guard.DomainChecks).
type Guards interface {
	CheckChange(
		ctx context.Context,
		id uuid.UUID,
		data action.Object,
		who *permission.RequestContext,
	) error
}

// Network asks the outside world whether the owner placed the token (netcheck.Config).
type Network interface {
	CheckOwnership(
		ctx context.Context,
		method, apexDomain, host, expectedToken string,
	) (bool, map[string]any, error)
}

// API is what the routes call: *Service.
type API interface {
	Verify(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in VerifyInput,
	) (Verification, error)
}
