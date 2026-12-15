// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.scan_findings — 1 vulnerability found by a ScanJob run. Dedupe across runs of the same
// ScanJob uses (scanJobId, category, endpoint) as the identity key (there's no separate ScanRun
// entity — only lastSeenAt distinguishes "still present" from "new"); scanning.Service.SubmitFindings
// does it, and reopens a fixed finding that is reported again, so fixed is not a terminal state.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/reconciler"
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
					"lastSeenAt",
				},
				Filters: []string{
					model.FieldScanJobID,
					model.FieldSeverity,
					model.FieldRemediationStatus,
					model.FieldCategory,
					model.FieldEndpoint,
				},
				DefaultSort: metadata.Ptr("-lastSeenAt"),
				MaxLimit:    model.DefaultMaxListLimit,
			},
		},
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
