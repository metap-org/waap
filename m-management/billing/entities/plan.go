// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.plans and waf.subscriptions — what each customer of the WAAP service may use (UC-70, 74).
//
// Owned by the billing domain (the zones domain asks it, in-process, what an account may use).
// waap has no tenants: the customer is an account (waf.accounts), a subscription is a row naming
// the account, and billing reads the limits from the plan rows when a zone or rule is created in it.
// Plans and subscriptions are edited by the operator, the system-wide admin; an account's own
// admin (an admin role held inside the account) sees its plan and asks for another.
//
// This is waap's own domain (docs/management/12-billing-plans.md). A limit of 0 means unlimited.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func PlanEntity() metadata.EntityDefinition {
	name := metadata.NewField(model.FieldName, "Name", metadata.KindString).Require().Sort()
	name.Unique = metadata.Ptr(true)
	return metadata.EntityDefinition{
		Name:      model.Plans,
		Label:     "Plan",
		TableName: reconciler.TableNameFor(model.Plans),
		Fields: []metadata.EntityField{
			name,
			metadata.NewField(model.FieldMaxZones, "Max zones (0 = unlimited)", metadata.KindNumber).
				Require(),
			metadata.NewField(model.FieldMaxRulesPerZone, "Max firewall rules per zone (0 = unlimited)", metadata.KindNumber).
				Require(),
			// The plan a customer without a subscription gets.
			metadata.NewField(model.FieldIsDefault, "Default plan", metadata.KindBoolean).Index(),
			metadata.NewField(model.FieldEnabled, "Enabled", metadata.KindBoolean).
				Index().
				WithWidget(metadata.WidgetSwitch),
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields:      []string{"name", "maxZones", "maxRulesPerZone", "isDefault", "enabled"},
			DefaultSort: metadata.Ptr("name"),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
	}
}

func SubscriptionEntity() metadata.EntityDefinition {
	// One subscription per account. A plain string, not a Reference: closing an account must not be
	// blocked by its subscription, and billing reads it by account id.
	customer := metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).
		Require().
		Index()
	customer.Unique = metadata.Ptr(true)
	return metadata.EntityDefinition{
		Name:      model.Subscriptions,
		Label:     "Subscription",
		TableName: reconciler.TableNameFor(model.Subscriptions),
		Fields: []metadata.EntityField{
			customer,
			metadata.RefField(model.FieldPlanID, "Plan", model.Plans, "name").Require().Index(),
			// A downgrade takes effect later (UC-73): the plan the customer moves to, and from when.
			// Plain strings: they are resolved against the plans at the time, and a plan removed
			// meanwhile just means the move does not happen.
			metadata.NewField(model.FieldPendingPlanID, "Pending plan", metadata.KindString),
			metadata.NewField(model.FieldPendingFrom, "Pending from", metadata.KindDatetime),
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields:   []string{"accountId", "planId"},
			Filters:  []string{model.FieldAccountID},
			MaxLimit: model.LargeMaxListLimit,
		}},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
	}
}

// PlanChangeRequestEntity is an account asking for another plan (UC-71, UC-73). The account cannot
// edit its subscription itself, so its admin asks; the operator approves (an upgrade applies at
// once, a downgrade from the end of the current period) or rejects with a reply.
func PlanChangeRequestEntity() metadata.EntityDefinition {
	// One waiting request per account, enforced by the database: openRequestKey is the account id
	// while the request waits and empty once decided, and empty values never collide.
	openKey := metadata.NewField(model.FieldOpenRequestKey, "Open request key", metadata.KindString)
	openKey.Unique = metadata.Ptr(true)
	return metadata.EntityDefinition{
		Name:      model.PlanChanges,
		Label:     "Plan change request",
		TableName: reconciler.TableNameFor(model.PlanChanges),
		Fields: []metadata.EntityField{
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).
				Require().
				Index(),
			// The account's name when it asked, so the operator's list reads without a lookup.
			metadata.NewField(model.FieldCustomerName, "Customer", metadata.KindString),
			metadata.RefField(model.FieldRequestedPlanID, "Requested plan", model.Plans, "name").
				Require().
				Index(),
			metadata.EnumField(model.FieldStatus, "Status", "pending", "approved", "rejected").
				Index(),
			metadata.NewField(model.FieldNote, "Customer note", metadata.KindString),
			metadata.NewField(model.FieldDecisionNote, "Reply", metadata.KindString),
			openKey,
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields:      []string{"customerName", "requestedPlanId", "status", "note"},
			Filters:     []string{"status", model.FieldAccountID},
			DefaultSort: metadata.Ptr("-createdAt"),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionRequestPlan,
				Label:       "Request a plan",
				Description: "Ask the service provider for another plan for an account.",
				Scope:       metadata.ActionScopeEntity,
				AnyMember:   true,
			},
			{
				Name:        model.ActionMyPlanRequests,
				Label:       "My requests",
				Description: "The plan change requests of an account the caller administers.",
				Scope:       metadata.ActionScopeEntity,
				AnyMember:   true,
			},
			{
				Name:        model.ActionDecidePlan,
				Label:       "Decide",
				Description: "Approve or reject a plan change request.",
				Scope:       metadata.ActionScopeRecord,
				Roles:       []string{permission.RoleAdmin},
			},
		},
	}
}

func init() {
	metadata.SubmitEntity(PlanEntity)
	metadata.SubmitEntity(PlanChangeRequestEntity)
	metadata.SubmitEntity(SubscriptionEntity)
}
