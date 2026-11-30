// Layer: APP · declared-action logic. metap serves POST /api/{entity}[/{id}]/actions/{action} and calls the handler registered in actions.go.

// Changing plan (UC-71, UC-73). An account cannot edit its own subscription, so its admin asks: a
// plan change request on the account. The operator (the tenant-wide admin) decides. Approving an upgrade
// applies at once; approving a downgrade applies from the end of the billing period
// (billingPeriod after approval: there is no payment, so no real period), by recording the move on
// the subscription (pendingPlanId, pendingFrom) and letting the plan resolution switch at that time.
//
// A downgrade never removes what the account already has: limits only stop new creates, so an
// account over the smaller plan keeps its zones and simply cannot add more (the grace UC-73 asks
// for, without a timer).
package billing

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// billingPeriod is how long after approval a downgrade waits before it applies.
const billingPeriod = 30 * 24 * time.Hour

// Request statuses (waf.plan_change_requests.status).
const (
	requestPending  = "pending"
	requestApproved = "approved"
	requestRejected = "rejected"
)

// effectivePlanID is the plan a subscription gives right now: a pending move once its time has come.
func effectivePlanID(sub crud.JsonObject, now time.Time) json.RawMessage {
	if pending, ok := jsonAsString(sub[model.FieldPendingPlanID]); ok && pending != "" {
		if from, ok := jsonAsString(sub[model.FieldPendingFrom]); ok {
			if at, err := time.Parse(time.RFC3339, from); err == nil && !at.After(now) {
				return sub[model.FieldPendingPlanID]
			}
		}
	}
	return sub[model.FieldPlanID]
}

// allowance orders plans for "is this an upgrade": unlimited is the largest. Two numbers, zones
// first, then rules per zone.
func allowance(p Plan) [2]int {
	rank := func(n int) int {
		if n == Unlimited {
			return int(^uint(0) >> 1)
		}
		return n
	}
	return [2]int{rank(p.MaxZones), rank(p.MaxRulesPerZone)}
}

// isUpgrade reports whether moving from -> to gives at least as much of everything and more of
// something. Any plan that gives less of something is a downgrade, so a customer is never moved to
// less before its period ends.
func isUpgrade(from, to Plan) bool {
	a, b := allowance(from), allowance(to)
	return b[0] >= a[0] && b[1] >= a[1] && b != a
}

func forbidden(msg string) error {
	return crud.NewServiceErrorMsg(http.StatusForbidden, errcode.Forbidden, msg)
}

func invalid(field, msg string) error {
	return crud.NewServiceErrorFields(http.StatusUnprocessableEntity, errcode.ValidationFailed, map[string][]string{field: {msg}})
}

func (p *PlanSource) planByID(ctx context.Context, id uuid.UUID) (Plan, bool) {
	got, err := p.Backend.Get(ctx, model.Plans, id, p.operatorRC())
	if err != nil {
		return Plan{}, false
	}
	return planFromRecord(got.Record), true
}

// isOperator reports whether the caller is the service provider's admin: the tenant-wide admin role.
// An admin role held inside one account is that account's admin, not an operator.
func isOperator(rc *permission.RequestContext) bool { return rc.IsAdmin() }

// managesAccount reports whether the caller may act for the account: an operator, or an admin
// whose role is held in that account.
func managesAccount(rc *permission.RequestContext, account uuid.UUID) bool {
	if isOperator(rc) {
		return true
	}
	for _, r := range rc.ScopedRoles {
		if r.Role == permission.RoleAdmin && r.ScopeType == model.ScopeAccount && r.ScopeID == account.String() {
			return true
		}
	}
	return false
}

// callerAccount is the account a request is about: the one named, else the only account the caller
// administers, else the default account.
func (p *PlanSource) callerAccount(ctx context.Context, rc *permission.RequestContext, named string) (uuid.UUID, error) {
	if named != "" {
		id, err := uuid.Parse(named)
		if err != nil {
			return uuid.Nil, invalid(model.FieldAccountID, "not a valid id")
		}
		return id, nil
	}
	var mine []string
	for _, r := range rc.ScopedRoles {
		if r.Role == permission.RoleAdmin && r.ScopeType == model.ScopeAccount {
			mine = append(mine, r.ScopeID)
		}
	}
	if len(mine) == 1 {
		return uuid.Parse(mine[0])
	}
	res, err := p.Backend.List(ctx, model.Accounts, query.ListInput{Limit: existenceCheckLimit, Filters: [][2]string{{model.FieldSlug, model.DefaultAccountSlug}}}, p.operatorRC())
	if err != nil {
		return uuid.Nil, err
	}
	if len(res.Data) == 0 {
		return uuid.Nil, invalid(model.FieldAccountID, "name an account")
	}
	return res.Data[0].ID, nil
}

// accountName reads an account's name for the request list; "" when it cannot be read.
func (p *PlanSource) accountName(ctx context.Context, account uuid.UUID) string {
	got, err := p.Backend.Get(ctx, model.Accounts, account, p.operatorRC())
	if err != nil {
		return ""
	}
	name, _ := jsonAsString(got.Record.Data[model.FieldName])
	return name
}

// RequestPlanChange records that an account wants another plan. Only that account's admin (or the
// operator) may ask, and only for an enabled plan other than the one it has.
func (p *PlanSource) RequestPlanChange(ctx context.Context, rc *permission.RequestContext, accountID, planID, note string) (crud.JsonObject, error) {
	if !p.enforced() {
		return nil, forbidden("Plans are not turned on.")
	}
	account, err := p.callerAccount(ctx, rc, accountID)
	if err != nil {
		return nil, err
	}
	if !managesAccount(rc, account) {
		return nil, forbidden("Only an admin of the account can ask for a plan change.")
	}
	id, err := uuid.Parse(planID)
	if err != nil {
		return nil, invalid(model.FieldPlanID, "not a valid id")
	}
	target, ok := p.planByID(ctx, id)
	if !ok {
		return nil, invalid(model.FieldPlanID, "no such plan")
	}
	enabled, err := p.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	offered := false
	for _, e := range enabled {
		offered = offered || e.ID == target.ID
	}
	if !offered {
		return nil, invalid(model.FieldPlanID, "this plan is not offered")
	}
	current, _, err := p.For(ctx, account)
	if err != nil {
		return nil, err
	}
	if current.ID == target.ID {
		return nil, invalid(model.FieldPlanID, "already on this plan")
	}
	rc0 := p.operatorRC()
	open, err := p.Backend.List(ctx, model.PlanChanges, query.ListInput{Limit: existenceCheckLimit, Filters: [][2]string{
		{model.FieldAccountID, account.String()}, {model.FieldStatus, requestPending}}}, rc0)
	if err != nil {
		return nil, err
	}
	if len(open.Data) > 0 {
		return nil, crud.NewServiceErrorMsg(http.StatusConflict, errcode.ValidationFailed, "There is already a request waiting for an answer.")
	}
	created, err := p.Backend.Create(ctx, model.PlanChanges, crud.JsonObject{
		model.FieldAccountID:       jsonStr(account.String()),
		model.FieldCustomerName:    jsonStr(p.accountName(ctx, account)),
		model.FieldRequestedPlanID: jsonStr(target.ID),
		model.FieldStatus:          jsonStr(requestPending),
		model.FieldNote:            jsonStr(note),
		model.FieldOpenRequestKey:  jsonStr(account.String()),
	}, rc0, nil)
	if err != nil {
		// Two requests at once both pass the check above; the unique key lets only one in.
		if se, ok := crud.AsServiceError(err); ok && se.Code == errcode.UniqueViolation {
			return nil, crud.NewServiceErrorMsg(http.StatusConflict, errcode.ValidationFailed, "There is already a request waiting for an answer.")
		}
		return nil, err
	}
	return crud.ToObject(map[string]any{"id": created.ID.String(), "status": requestPending}, nil)
}

// MyPlanRequests lists an account's requests, newest first.
func (p *PlanSource) MyPlanRequests(ctx context.Context, rc *permission.RequestContext, accountID string) ([]map[string]any, error) {
	out := []map[string]any{}
	if !p.enforced() {
		return out, nil
	}
	account, err := p.callerAccount(ctx, rc, accountID)
	if err != nil {
		return nil, err
	}
	if !managesAccount(rc, account) {
		return nil, forbidden("Only an admin of the account can see its plan requests.")
	}
	sortExpr := "-createdAt"
	res, err := p.Backend.List(ctx, model.PlanChanges, query.ListInput{Limit: 20, Sort: &sortExpr,
		Filters: [][2]string{{model.FieldAccountID, account.String()}}}, p.operatorRC())
	if err != nil {
		return nil, err
	}
	for _, r := range res.Data {
		status, _ := jsonAsString(r.Data[model.FieldStatus])
		reply, _ := jsonAsString(r.Data[model.FieldDecisionNote])
		planID, _ := jsonAsString(r.Data[model.FieldRequestedPlanID])
		name := ""
		if id, err := uuid.Parse(planID); err == nil {
			if pl, ok := p.planByID(ctx, id); ok {
				name = pl.Name
			}
		}
		out = append(out, map[string]any{"id": r.ID.String(), "status": status, "planId": planID, "planName": name, "reply": reply, "createdAt": r.CreatedAt})
	}
	return out, nil
}

// DecidePlanChange approves or rejects a request. Only the operator may.
func (p *PlanSource) DecidePlanChange(ctx context.Context, rc *permission.RequestContext, requestID uuid.UUID, approve bool, note string, now time.Time) (map[string]any, error) {
	if !p.enforced() || !isOperator(rc) {
		return nil, forbidden("Only the service provider's admin can decide a plan change.")
	}
	op := p.operatorRC()
	req, err := p.Backend.Get(ctx, model.PlanChanges, requestID, op)
	if err != nil {
		return nil, err
	}
	if status, _ := jsonAsString(req.Record.Data[model.FieldStatus]); status != requestPending {
		return nil, crud.NewServiceErrorMsg(http.StatusConflict, errcode.ValidationFailed, "This request was already decided.")
	}
	status := requestRejected
	if approve {
		status = requestApproved
	}
	// Claim the request first, on the version just read: of two deciders only one wins (the other
	// gets version_conflict), and nothing is applied for a request somebody else already decided.
	patch := crud.JsonObject{model.FieldStatus: jsonStr(status), model.FieldDecisionNote: jsonStr(note), model.FieldOpenRequestKey: json.RawMessage("null")}
	claimed, err := p.Backend.Update(ctx, model.PlanChanges, requestID, req.Record.Version, patch, op, nil)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"status": status, "applied": "none"}
	if approve {
		applied, err := p.applyPlanChange(ctx, req.Record.Data, now)
		if err != nil {
			// Not applied: hand the request back so it can be decided again, instead of leaving an
			// "approved" that never happened.
			reopen := crud.JsonObject{model.FieldStatus: jsonStr(requestPending), model.FieldDecisionNote: json.RawMessage("null"),
				model.FieldOpenRequestKey: req.Record.Data[model.FieldAccountID]}
			if _, rerr := p.Backend.Update(ctx, model.PlanChanges, requestID, claimed.Version, reopen, op, nil); rerr != nil {
				slog.Error("plan change could not be applied and the request could not be reopened", "request", requestID, "error", err, "reopen_error", rerr)
			}
			return nil, err
		}
		result["applied"] = applied
	}
	return result, nil
}

// applyPlanChange puts an approved request on the account's subscription and says how it applied:
// "now" for an upgrade, "scheduled" for a downgrade.
func (p *PlanSource) applyPlanChange(ctx context.Context, request crud.JsonObject, now time.Time) (string, error) {
	op := p.operatorRC()
	accountRaw, _ := jsonAsString(request[model.FieldAccountID])
	account, err := uuid.Parse(accountRaw)
	if err != nil {
		return "", err
	}
	targetRaw, _ := jsonAsString(request[model.FieldRequestedPlanID])
	targetID, err := uuid.Parse(targetRaw)
	if err != nil {
		return "", err
	}
	target, ok := p.planByID(ctx, targetID)
	if !ok {
		return "", invalid(model.FieldPlanID, "the requested plan no longer exists")
	}
	current, _, err := p.For(ctx, account)
	if err != nil {
		return "", err
	}
	subs, err := p.Backend.List(ctx, model.Subscriptions, query.ListInput{Limit: existenceCheckLimit,
		Filters: [][2]string{{model.FieldAccountID, account.String()}}}, op)
	if err != nil {
		return "", err
	}
	immediate := current.ID == "" || isUpgrade(current, target) // the fallback plan has no id to wait on
	if len(subs.Data) == 0 {
		data := crud.JsonObject{model.FieldAccountID: jsonStr(account.String()), model.FieldPlanID: jsonStr(current.ID)}
		if immediate {
			data[model.FieldPlanID] = jsonStr(target.ID)
		} else {
			data[model.FieldPendingPlanID] = jsonStr(target.ID)
			data[model.FieldPendingFrom] = jsonStr(now.Add(billingPeriod).UTC().Format(time.RFC3339))
		}
		_, err := p.Backend.Create(ctx, model.Subscriptions, data, op, nil)
		return appliedWord(immediate), err
	}
	sub := subs.Data[0]
	var patch crud.JsonObject
	if immediate {
		// Moving up replaces any move that was waiting.
		patch = crud.JsonObject{model.FieldPlanID: jsonStr(target.ID), model.FieldPendingPlanID: json.RawMessage("null"), model.FieldPendingFrom: json.RawMessage("null")}
	} else {
		patch = crud.JsonObject{model.FieldPendingPlanID: jsonStr(target.ID), model.FieldPendingFrom: jsonStr(now.Add(billingPeriod).UTC().Format(time.RFC3339))}
	}
	_, err = p.Backend.Update(ctx, model.Subscriptions, sub.ID, sub.Version, patch, op, nil)
	return appliedWord(immediate), err
}

func appliedWord(immediate bool) string {
	if immediate {
		return "now"
	}
	return "scheduled"
}

func jsonStr(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

type requestPlanIn struct {
	// AccountID names the account; empty means the only one the caller administers, else the default.
	AccountID string `json:"accountId"`
	PlanID    string `json:"planId"`
	Note      string `json:"note"`
}

// RequestPlan is the action waf.plan_change_requests.requestPlan: an account asks for a plan.
func RequestPlan(cfg Config, _ *web.State) action.Action {
	return action.Entity(model.PlanChanges, model.ActionRequestPlan,
		func(ctx context.Context, a *action.Ctx, in requestPlanIn) (crud.JsonObject, error) {
			return cfg.PlanSource(a.Records).RequestPlanChange(ctx, a.RC, in.AccountID, in.PlanID, in.Note)
		})
}

type myRequestsIn struct {
	AccountID string `json:"accountId"`
}

// MyPlanRequests is the action waf.plan_change_requests.myPlanRequests: an account's own requests.
func MyPlanRequests(cfg Config, _ *web.State) action.Action {
	return action.Entity(model.PlanChanges, model.ActionMyPlanRequests,
		func(ctx context.Context, a *action.Ctx, in myRequestsIn) (map[string]any, error) {
			list, err := cfg.PlanSource(a.Records).MyPlanRequests(ctx, a.RC, in.AccountID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"requests": list}, nil
		})
}

type decidePlanIn struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

// DecidePlan is the action waf.plan_change_requests.decidePlan: the operator approves or rejects.
// It is declared on one record but reads that record itself, under the request's own lock, so it is
// written as an entity action: the framework does not read the record first.
func DecidePlan(cfg Config, _ *web.State) action.Action {
	return action.Entity(model.PlanChanges, model.ActionDecidePlan,
		func(ctx context.Context, a *action.Ctx, in decidePlanIn) (map[string]any, error) {
			return cfg.PlanSource(a.Records).DecidePlanChange(ctx, a.RC, a.ID, in.Approve, in.Note, time.Now())
		})
}
