// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.accounts — a unit inside a tenant (an org) that groups zones: a business unit, a project, a
// customer of an agency (UC-02). A role can be held only inside one account (metap's scoped roles,
// scope type "account"), so a team sees and edits only the zones of its own account.
//
// Every tenant has at least the "default" account, created with its first zone, so a tenant that
// never uses accounts never sees them. An account is closed, not deleted, and only once none of its
// zones is running (guardedbackend); a closed account takes no new zones.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func AccountEntity() metadata.EntityDefinition {
	// Unique per tenant (the default scope), among accounts that still exist.
	slug := metadata.NewField(model.FieldSlug, "Slug", metadata.KindString).Require().Index()
	slug.Unique = metadata.Ptr(true)
	name := metadata.NewField(model.FieldName, "Name", metadata.KindString).Require().Sort()
	name.Searchable = metadata.Ptr(true)

	return metadata.EntityDefinition{
		Name:      model.Accounts,
		Label:     "Account",
		TableName: reconciler.TableNameFor(model.Accounts),
		Fields: []metadata.EntityField{
			name,
			slug,
			metadata.EnumField(model.FieldStatus, "Status", model.AccountActive, model.AccountClosed).
				Index(),
			// Whether changes to the policy of this account's zones need a change request (guard/changecontrol.go).
			metadata.EnumField(
				model.FieldChangeControl,
				"Change control",
				model.ChangeControlOff,
				model.ChangeControlReview,
				model.ChangeControlFourEyes,
			),
			// Under four-eyes with fewer than two people who could approve: change requests wait for
			// nobody. Written by the system's watch only (account.Watch).
			metadata.NewField(
				model.FieldApproversShortSince,
				"Approvers short since",
				metadata.KindDatetime,
			),
			metadata.NewField(
				model.FieldApproversNotifiedAt,
				"Approvers last told",
				metadata.KindDatetime,
			),
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields: []string{"name", "slug", "status"},
			// changeControl: the watch lists the accounts under four-eyes.
			Filters:        []string{"status", model.FieldSlug, model.FieldChangeControl},
			RequiredFields: []string{"name"},
			DefaultSort:    metadata.Ptr("name"),
			MaxLimit:       model.DefaultMaxListLimit,
		}},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionApproverStatus,
				Label:       "Approver status",
				Description: "How many people could approve a change under the account's change control.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
		},
		Workflow: &metadata.EntityWorkflow{
			StateField:     model.FieldStatus,
			InitialState:   model.AccountActive,
			TerminalStates: []string{model.AccountClosed},
			Transitions: []metadata.WorkflowTransition{
				metadata.Transition(
					model.AccountClose,
					model.AccountActive,
					model.AccountClosed,
					"Close",
				),
			},
		},
		Scopes: []permission.ScopeBinding{metadata.ScopeSelf(model.ScopeAccount)},
		Audit:  &metadata.EntityAuditConfig{Enabled: true},
	}
}

func init() { metadata.SubmitEntity(AccountEntity) }
