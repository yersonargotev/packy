package capabilitypack

import "github.com/yersonargotev/packy/internal/failurecode"

const ProjectLifecycleJSONSchemaVersion = 2

// JSONProjectFailure is the one JSON document of a failed project lifecycle
// command. Preview is the project preview report the command computed before
// it failed, carrying its disposition, blockers, and remediation.
type JSONProjectFailure struct {
	SchemaVersion     int               `json:"schema_version"`
	Report            string            `json:"report"`
	Operation         string            `json:"operation"`
	Stage             string            `json:"stage"`
	Error             failurecode.Error `json:"error"`
	ActionsExecuted   *int              `json:"actions_executed,omitempty"`
	ApprovalRequested *bool             `json:"approval_requested,omitempty"`
	Preview           any               `json:"preview,omitempty"`
}

func JSONProjectFailureFor(operation, stage string, err error) JSONProjectFailure {
	result := JSONProjectFailure{
		SchemaVersion: ProjectLifecycleJSONSchemaVersion,
		Report:        "project-lifecycle-failure",
		Operation:     operation,
		Stage:         stage,
		Error:         failurecode.For(err),
	}
	if stage == "preview" || stage == "blocked" {
		no, zero := false, 0
		result.ApprovalRequested, result.ActionsExecuted = &no, &zero
	}
	return result
}
