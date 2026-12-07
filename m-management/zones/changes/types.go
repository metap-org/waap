// Layer: APP · types. What a change request is made of and what its actions answer.

package changes

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/policy"
)

// Operation kinds.
const (
	OpCreate = "create"
	OpUpdate = "update"
	OpDelete = "delete"
)

// MaxOperations bounds one change: it is applied in one transaction.
const MaxOperations = 200

// Operation is one write the change makes.
type Operation struct {
	Op     string `json:"op"`
	Entity string `json:"entity"`
	// ID is the record an update or delete is of.
	ID string `json:"id,omitempty"`
	// Data is the new record of a create, or the fields an update sets.
	Data action.Object `json:"data,omitempty"`
}

// DiffEntry is one record the change adds, alters or removes. Before and After are absent for a
// record that did not exist before or does not exist after.
type DiffEntry struct {
	Kind   string        `json:"kind"`
	Entity string        `json:"entity"`
	ID     string        `json:"id,omitempty"`
	Before action.Object `json:"before,omitempty"`
	After  action.Object `json:"after,omitempty"`
}

// CheckError is why the operations could not be applied.
type CheckError struct {
	// Operation is the index of the one that failed.
	Operation   int                 `json:"operation"`
	Code        string              `json:"code"`
	Message     string              `json:"message,omitempty"`
	FieldErrors map[string][]string `json:"fieldErrors,omitempty"`
}

// CheckResult is what the last check found. OK means the change can be submitted.
type CheckResult struct {
	OK       bool             `json:"ok"`
	Error    *CheckError      `json:"error,omitempty"`
	Findings []policy.Finding `json:"findings"`
}

// Status is what reject and cancel answer.
type Status struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// Outcome is what the other change actions answer.
type Outcome struct {
	ID               string      `json:"id"`
	Status           string      `json:"status"`
	Check            CheckResult `json:"check"`
	Diff             []DiffEntry `json:"diff"`
	PublishedVersion int         `json:"publishedVersion,omitempty"`
}
