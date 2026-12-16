// Layer: APP · service. "Assign to me" on a finding (action claim).

package scanning

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// ClaimFinding is the action waf.scan_findings.claim: the caller becomes the one working on the
// finding ("My findings" lists what is assigned to them). The write goes through the record service
// as the caller, so it needs the right to update the finding.
func (s Service) ClaimFinding(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (action.Record, error) {
	if who.UserID == "" {
		return action.Record{}, action.BadRequest("Only a member can take a finding.")
	}
	got, err := s.Records.Get(ctx, model.ScanFindings, id, who)
	if err != nil {
		return action.Record{}, err
	}
	return s.Records.Update(
		ctx,
		model.ScanFindings,
		id,
		got.Record.Version,
		action.Object{model.FieldAssignedTo: jsonStr(who.UserID)},
		who,
		nil,
	)
}
