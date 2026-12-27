// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.scan_jobs — a recurring scan config (not a single run). status tracks the latest run, not
// the job's own lifecycle — it loops (idle/completed/failed -> queued -> running ->
// completed/failed), it doesn't terminate. TerminalStates is left empty on purpose: a recurring
// job genuinely has no terminal state.
//
// Actually running a scan (the DAST engine itself) is out of this entity's/portal's scope — this
// is a waf.scan_jobs/waf.scan_findings storage/config concern only. Something external reads
// status: queued records and drives them through start/complete/fail via the generic transition
// API.
//
// zoneId is a plain string, not Reference. That dates from when waf.zones was served by another
// service; the domains are one process now, and the field has not been changed since. It is declared
// RefersTo(waf.zones) (roadmap 116), which says what it points at; `?expand=` was resolved by the
// API gateway this product no longer runs.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/m-management/zonehistory"
	"github.com/metap-org/waap/model"
)

func ScanJobEntity() metadata.EntityDefinition {
	return metadata.EntityDefinition{
		Name:      model.ScanJobs,
		Label:     "Scan Job",
		TableName: reconciler.TableNameFor(model.ScanJobs),
		Fields: []metadata.EntityField{
			metadata.NewField(model.FieldZoneID, "Zone", metadata.KindString).
				Require().
				Index().
				RefersTo(model.Zones),
			// The zone's account, copied in by scanning.Accounted on every write: what a role held only
			// inside an account reaches (a scope is read off the record itself).
			metadata.NewField(model.FieldAccountID, "Account", metadata.KindString).Index(),
			zonehistory.Field(),
			metadata.EnumField(model.FieldScanType, "Scan Type", "quickScan", "fullScan", "apiScan").
				Require().
				Index(),
			metadata.NewField(model.FieldSchedule, "Schedule (cron)", metadata.KindString),
			metadata.EnumField(model.FieldStatus, "Status", "idle", "queued", "running", "completed", "failed").
				Index(),
			metadata.NewField(model.FieldLastRunAt, "Last Run At", metadata.KindDatetime).Sort(),
		},
		ListViews: []metadata.EntityListView{{
			Name: "default", Label: "Default",
			Fields:      []string{model.FieldZoneID, "scanType", "schedule", "status", "lastRunAt"},
			Filters:     []string{model.FieldZoneID, "status", model.FieldAccountID},
			DefaultSort: metadata.Ptr("-createdAt"),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		// A role held only inside an account reaches the scan jobs of that account's zones.
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldZoneID, "-createdAt"}},
		},
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			zonehistory.Scope(),
		},
		Workflow: &metadata.EntityWorkflow{
			StateField:     model.FieldStatus,
			InitialState:   model.ScanJobIdle,
			TerminalStates: []string{},
			Transitions: []metadata.WorkflowTransition{
				metadata.Transition(
					model.ScanJobRun,
					model.ScanJobIdle,
					model.ScanJobQueued,
					"Run",
				),
				metadata.Transition(
					model.ScanJobRun,
					model.ScanJobCompleted,
					model.ScanJobQueued,
					"Run again",
				),
				metadata.Transition(
					model.ScanJobRun,
					model.ScanJobFailed,
					model.ScanJobQueued,
					"Retry",
				),
				metadata.Transition(
					model.ScanJobStart,
					model.ScanJobQueued,
					model.ScanJobRunning,
					"Start",
				),
				metadata.Transition(
					model.ScanJobComplete,
					model.ScanJobRunning,
					model.ScanJobCompleted,
					"Complete",
				),
				metadata.Transition(
					model.ScanJobFail,
					model.ScanJobRunning,
					model.ScanJobFailed,
					"Fail",
				),
			},
		},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
		Actions: []metadata.EntityAction{
			{
				Name:        model.ActionRun,
				Label:       "Run scan now",
				Description: "Queues the job and hands it to the scanner.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "transition",
			},
		},
	}
}

func init() { metadata.SubmitEntity(ScanJobEntity) }
