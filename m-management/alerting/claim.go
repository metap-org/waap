// Layer: APP · service. "Take it": an incident assigned to the caller (action claim).

package alerting

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// Claim is the action waf.incidents.claim: the caller becomes the one handling the incident, and an
// incident nobody had acknowledged yet is acknowledged, in one step. A resolved incident is not
// taken. Both writes go through the record service as the caller, so each needs the permission it
// would need from the portal's own buttons.
func (s Service) Claim(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (action.Record, error) {
	if who.UserID == "" {
		return action.Record{}, action.BadRequest("Only a member can take an incident.")
	}
	got, err := s.Records.Get(ctx, model.Incidents, id, who)
	if err != nil {
		return action.Record{}, err
	}
	incident := got.Record
	status := ""
	if incident.Status != nil {
		status = *incident.Status
	}
	if status == model.IncidentResolved {
		return action.Record{}, action.Conflict(
			model.ErrAlreadyClosed,
			"This incident is resolved.",
		)
	}
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return action.Record{}, err
	}
	var taken action.Record
	err = unit.Step(ctx, "take incident", func(ctx context.Context) error {
		assigned := action.Object{model.FieldAssignedTo: jsonStr(who.UserID)}
		if status == model.IncidentOpen {
			taken, err = s.Records.Transition(ctx, model.Incidents, id, action.Move{
				Action:          model.IncidentAcknowledge,
				ExpectedVersion: incident.Version,
			}, assigned, who, nil)
			return err
		}
		taken, err = s.Records.Update(
			ctx,
			model.Incidents,
			id,
			incident.Version,
			assigned,
			who,
			nil,
		)
		return err
	})
	if err != nil {
		return action.Record{}, err
	}
	return taken, unit.Close(ctx)
}
