// Layer: APP · service. What is refused before anything is applied.

package changes

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// authorize refuses a caller who may not make every kind of write the operations make. Applying them
// checks each record as well; this is what stops someone with no right to the policy at all, whose
// operations would otherwise fail on something else first.
func (s Service) authorize(
	ctx context.Context,
	ops []Operation,
	rc *permission.RequestContext,
) error {
	checks := map[string]func(context.Context, *permission.RequestContext, string) (permission.PermissionDecision, error){
		OpCreate: s.Permissions.CanCreateEntity,
		OpUpdate: s.Permissions.CanUpdateEntity,
		OpDelete: s.Permissions.CanDeleteEntity,
	}
	for _, op := range ops {
		decision, err := checks[op.Op](ctx, rc, op.Entity)
		if err != nil {
			return err
		}
		if !decision.Allowed {
			return forbidden(errcode.Forbidden, "You may not "+op.Op+" "+op.Entity+".")
		}
	}
	return nil
}

// validateShape checks what can be checked without the zone's records.
func validateShape(ops []Operation) error {
	if len(ops) == 0 {
		return invalid("a change needs at least one operation")
	}
	if len(ops) > MaxOperations {
		return invalid("a change takes at most %d operations", MaxOperations)
	}
	seen := map[string]bool{}
	for i, op := range ops {
		if op.Entity == model.Zones {
			if err := validateZoneOperation(i, op); err != nil {
				return err
			}
		} else if !versions.IsVersioned(op.Entity) {
			return invalid("operation %d: %q is not part of a zone's policy", i, op.Entity)
		}
		switch op.Op {
		case OpCreate:
			if op.ID != "" || len(op.Data) == 0 {
				return invalid("operation %d: a create takes data and no id", i)
			}
			continue
		case OpUpdate:
			if len(op.Data) == 0 {
				return invalid("operation %d: an update takes data", i)
			}
		case OpDelete:
			if len(op.Data) != 0 {
				return invalid("operation %d: a delete takes no data", i)
			}
		default:
			return invalid("operation %d: op must be create, update or delete", i)
		}
		if _, err := uuid.Parse(op.ID); err != nil {
			return invalid("operation %d: id is required", i)
		}
		if seen[op.ID] {
			return invalid("operation %d: one change touches a record once", i)
		}
		seen[op.ID] = true
	}
	return nil
}

// validateZoneOperation: of the zone itself, a change may only update the settings that change how
// traffic is handled.
func validateZoneOperation(i int, op Operation) error {
	if op.Op != OpUpdate {
		return invalid("operation %d: a change only updates its zone", i)
	}
	for field := range op.Data {
		if !slices.Contains(guard.ZoneTrafficSettings, field) {
			return invalid("operation %d: %q is not a setting a change request changes", i, field)
		}
	}
	return nil
}

func touchesZone(ops []Operation) bool {
	return slices.ContainsFunc(ops, func(op Operation) bool { return op.Entity == model.Zones })
}
