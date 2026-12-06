// Layer: APP · service. How a person's change to an account is written.

// Package account is waf.accounts written out: routes.go → handler.go → service.go. An account is
// a customer; its change control decides how its zones' rules may be changed.
package account

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// minFourEyesApprovers: with one, that person's own changes could never be approved.
const minFourEyesApprovers = 2

// Service writes accounts through metap's record service.
type Service struct {
	records crud.RecordBackend
	// approvers counts who could approve under four-eyes; nil skips that check.
	approvers guard.ApproverCounter
}

func NewService(records crud.RecordBackend, approvers guard.ApproverCounter) *Service {
	return &Service{records: records, approvers: approvers}
}

// Create adds an account.
func (s *Service) Create(ctx context.Context, who *permission.RequestContext, data crud.JsonObject, reason *string) (crud.RecordDto, error) {
	// 1. Two-person approval is switched on only with two people who could approve.
	if asksFourEyes(data) {
		if err := s.requireApprovers(ctx, uuid.Nil, who); err != nil {
			return crud.RecordDto{}, err
		}
	}
	return s.records.Create(ctx, model.Accounts, data, who, reason)
}

// Update changes an account's fields.
func (s *Service) Update(ctx context.Context, who *permission.RequestContext, id uuid.UUID, version int32, data crud.JsonObject, reason *string) (crud.RecordDto, error) {
	// 1. Two-person approval is switched on only with two people who could approve. An edit of an
	// account that already has it, a rename say, is not switching it on.
	if asksFourEyes(data) && s.approvers != nil {
		got, err := s.records.Get(ctx, model.Accounts, id, who)
		if err != nil {
			return crud.RecordDto{}, err
		}
		if !asksFourEyes(got.Record.Data) {
			if err := s.requireApprovers(ctx, id, who); err != nil {
				return crud.RecordDto{}, err
			}
		}
	}
	return s.records.Update(ctx, model.Accounts, id, version, data, who, reason)
}

// Transition runs a workflow action. Closing is refused while a zone of the account is running.
func (s *Service) Transition(ctx context.Context, who *permission.RequestContext, id uuid.UUID, name string, version int32, data crud.JsonObject, reason *string) (crud.RecordDto, error) {
	// 1. An account with running zones cannot be closed.
	if name == model.AccountClose {
		if err := s.refuseCloseWhileRunning(ctx, id, who); err != nil {
			return crud.RecordDto{}, err
		}
	}
	return s.records.Transition(ctx, model.Accounts, id, name, version, data, who, reason)
}

// Delete removes an account.
func (s *Service) Delete(ctx context.Context, who *permission.RequestContext, id uuid.UUID, version int32, reason *string) (crud.RecordDto, error) {
	return s.records.Delete(ctx, model.Accounts, id, version, who, reason)
}

func asksFourEyes(data crud.JsonObject) bool {
	mode, _ := jx.AsString(data[model.FieldChangeControl])
	return mode == model.ChangeControlFourEyes
}

// requireApprovers judges the moment of switching on; people leaving later is not watched.
func (s *Service) requireApprovers(ctx context.Context, accountID uuid.UUID, who *permission.RequestContext) error {
	if s.approvers == nil {
		return nil
	}
	count, err := s.approvers.CountApprovers(ctx, accountID, who)
	if err != nil || count >= minFourEyesApprovers {
		return err
	}
	return crud.NewServiceErrorFields(http.StatusUnprocessableEntity, errcode.ValidationFailed, map[string][]string{
		model.FieldChangeControl: {"Two people who may change the rules are needed before two-person approval can be switched on."},
	})
}

// runningZoneStates are the zone states in which an account still has traffic going through it.
var runningZoneStates = []string{model.ZoneStatusActive, model.ZoneStatusPaused}

// refuseCloseWhileRunning is UC-02's exception: closing is refused while a zone of the account is
// running, and the answer names them.
func (s *Service) refuseCloseWhileRunning(ctx context.Context, accountID uuid.UUID, who *permission.RequestContext) error {
	const show = 5
	var names []string
	var total int64
	for _, state := range runningZoneStates {
		res, err := s.records.List(ctx, model.Zones, query.ListInput{
			Limit: show, WithTotal: true,
			Filters: [][2]string{{model.FieldAccountID, accountID.String()}, {model.FieldStatus, state}},
		}, who)
		if err != nil {
			return err
		}
		if res.Page.Total != nil {
			total += *res.Page.Total
		} else {
			total += int64(len(res.Data))
		}
		for _, z := range res.Data {
			if h, ok := jx.AsString(z.Data[model.FieldHostname]); ok && len(names) < show {
				names = append(names, h)
			}
		}
	}
	if total == 0 {
		return nil
	}
	more := ""
	if total > int64(len(names)) {
		more = fmt.Sprintf(" and %d more", total-int64(len(names)))
	}
	return crud.NewServiceErrorMsg(http.StatusConflict, model.ErrAccountInUse,
		fmt.Sprintf("This account still has running zones: %s%s. Pause and remove them, or move them first.", strings.Join(names, ", "), more))
}

// Backend is the service for a caller that holds a crud.RecordBackend: route waf.accounts to it.
func (s *Service) Backend() crud.RecordBackend { return backend{RecordBackend: s.records, accounts: s} }

type backend struct {
	crud.RecordBackend
	accounts *Service
}

func (b backend) Create(ctx context.Context, _ string, data crud.JsonObject, rc *permission.RequestContext, reason *string) (crud.RecordDto, error) {
	return b.accounts.Create(ctx, rc, data, reason)
}

func (b backend) Update(ctx context.Context, _ string, id uuid.UUID, version int32, data crud.JsonObject, rc *permission.RequestContext, reason *string) (crud.RecordDto, error) {
	return b.accounts.Update(ctx, rc, id, version, data, reason)
}

func (b backend) Transition(ctx context.Context, _ string, id uuid.UUID, action string, version int32, data crud.JsonObject, rc *permission.RequestContext, reason *string) (crud.RecordDto, error) {
	return b.accounts.Transition(ctx, rc, id, action, version, data, reason)
}
