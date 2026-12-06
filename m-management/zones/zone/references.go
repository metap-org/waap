// Layer: APP · service. Refuses to delete a zone that is still referenced.

package zone

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// refuseIfReferenced refuses while scan jobs or incidents still point at the zone. Both are entities
// of this same service, read as the caller, so the check runs with the caller's own permissions: a
// caller who may not read them cannot delete the zone.
//
// waf.security_events is deliberately not checked: it is an append-only log in the Analytics plane,
// and a deleted zone's history ageing out by TTL is correct, not an orphan.
func (s *Service) refuseIfReferenced(ctx context.Context, who *permission.RequestContext, zoneID uuid.UUID) error {
	for _, entity := range []string{model.ScanJobs, model.Incidents} {
		found, err := s.store.first(ctx, who, entity, model.FieldZoneID, zoneID.String())
		if err != nil {
			return err
		}
		if found != nil {
			return crud.NewServiceErrorMsg(http.StatusConflict, errcode.RecordReferenced,
				fmt.Sprintf("This zone is still referenced by %q and cannot be deleted.", entity))
		}
	}
	return nil
}
