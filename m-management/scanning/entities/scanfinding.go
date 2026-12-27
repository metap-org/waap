// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.scan_findings — 1 vulnerability found by a ScanJob run. Dedupe across runs of the same
// ScanJob uses (scanJobId, category, endpoint) as the identity key (there's no separate ScanRun
// entity — only lastSeenAt distinguishes "still present" from "new"); scanning.Service.SubmitFindings
// does it, and reopens a fixed finding that is reported again, so fixed is not a terminal state.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/m-management/zonehistory"
	"github.com/metap-org/waap/model"
)

func ScanFindingEntity() metadata.EntityDefinition {
	return metadata.EntityDefinition{
		Name:      model.ScanFindings,
		Label:     "Scan Finding",
		TableName: reconciler.TableNameFor(model.ScanFindings),
		Fields: []metadata.EntityField{
			metadata.RefField(model.FieldScanJobID, "Scan Job", model.ScanJobs, "scanType").
				Require().
				Index(),
			// The job's zone, copied in with its account: what a role on the zone reaches.
			metadata.NewField(model.FieldZoneID, "Zone", metadata.KindString).
				Index().
				RefersTo(model.Zones),
			// The job's account, copied in when the finding is recorded (scanning.SubmitFindings).
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			zonehistory.Field(),
			// Who works on it (a metap user id): set by the claim action, or by an edit.
			metadata.NewField(model.FieldAssignedTo, "Assigned To", metadata.KindString).Index(),
			metadata.EnumField(model.FieldSeverity, "Severity", "info", "low", "medium", "high", "critical").
				Require().
				Index(),
			metadata.NewField(model.FieldCategory, "Category", metadata.KindString).
				Require().
				Index().
				Sort(),
			metadata.NewField(model.FieldEndpoint, "Endpoint", metadata.KindString).Require(),
			metadata.NewField(model.FieldDescription, "Description", metadata.KindString),
			metadata.EnumField(model.FieldRemediationStatus, "Remediation Status", "open", "confirmed", "falsePositive", "fixed", "accepted").
				Index(),
			metadata.NewField(model.FieldFirstSeenAt, "First Seen At", metadata.KindDatetime).
				Sort(),
			metadata.NewField(model.FieldLastSeenAt, "Last Seen At", metadata.KindDatetime).Sort(),
		},
		ListViews: []metadata.EntityListView{
			{
				Name:  "default",
				Label: "Default",
				Fields: []string{
					"scanJobId",
					"severity",
					"category",
					"endpoint",
					"remediationStatus",
					model.FieldAssignedTo,
					"lastSeenAt",
				},
				Filters: []string{
					model.FieldScanJobID,
					model.FieldSeverity,
					model.FieldRemediationStatus,
					model.FieldCategory,
					model.FieldEndpoint,
					model.FieldAccountID,
					model.FieldZoneID,
					model.FieldAssignedTo,
				},
				DefaultSort: metadata.Ptr("-lastSeenAt"),
				MaxLimit:    model.DefaultMaxListLimit,
			},
		},
		// A role held only inside an account reaches the findings of that account's zones.
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldAccountID, "-" + model.FieldLastSeenAt}},
			{Fields: []string{model.FieldScanJobID, "-" + model.FieldLastSeenAt}},
		},
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			zonehistory.Scope(),
		},
		Actions: []metadata.EntityAction{{
			Name:        model.ActionClaim,
			Label:       "Assign to me",
			Description: "Makes the caller the one working on this finding.",
			Scope:       metadata.ActionScopeRecord,
			Requires:    "update",
		}},
		Workflow: &metadata.EntityWorkflow{
			StateField:   model.FieldRemediationStatus,
			InitialState: model.FindingOpen,
			TerminalStates: []string{
				model.FindingFalsePositive,
				model.FindingAccepted,
			},
			Transitions: []metadata.WorkflowTransition{
				metadata.Transition(
					model.FindingConfirm,
					model.FindingOpen,
					model.FindingConfirmed,
					"Confirm",
				),
				metadata.Transition(
					model.FindingMarkFixed,
					model.FindingConfirmed,
					model.FindingFixed,
					"Mark Fixed",
				),
				metadata.Transition(
					model.FindingMarkFalsePositive,
					model.FindingOpen,
					model.FindingFalsePositive,
					"Mark False Positive",
				),
				metadata.Transition(
					model.FindingReopen,
					model.FindingFixed,
					model.FindingOpen,
					"Reopen",
				),
				metadata.Transition(
					model.FindingAccept,
					model.FindingOpen,
					model.FindingAccepted,
					"Accept Risk",
				),
			},
		},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
	}
}

func init() { metadata.SubmitEntity(ScanFindingEntity) }

// assignedTo is a metap user id: shown as the user's email (GET /users), as on incidents.
func scanFindingFieldDisplayHints() []metadata.FieldDisplayHint {
	return []metadata.FieldDisplayHint{
		{Field: model.FieldAssignedTo, ResolveVia: metadata.Ptr("users")},
	}
}

func init() { metadata.SubmitFieldDisplayHints(model.ScanFindings, scanFindingFieldDisplayHints) }
