package cli

import (
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/failurecode"
)

// projectVerificationReport is the `project-verification` document of
// `packy verify --json`.
type projectVerificationReport struct {
	SchemaVersion int                                         `json:"schema_version"`
	Report        string                                      `json:"report"`
	ProjectRoot   string                                      `json:"project_root"`
	Result        capabilitypack.ProjectVerificationResult    `json:"result"`
	Summary       capabilitypack.ProjectVerificationSummary   `json:"summary"`
	Entries       []capabilitypack.ProjectVerificationEntry   `json:"entries"`
	Findings      []capabilitypack.ProjectVerificationFinding `json:"findings"`
	// Error is present exactly when Result is failed.
	Error *failurecode.Error `json:"error,omitempty"`
}

func newProjectVerificationReport(report capabilitypack.ProjectVerificationReport) projectVerificationReport {
	document := projectVerificationReport{
		SchemaVersion: 2, Report: "project-verification", ProjectRoot: report.ProjectRoot, Result: report.Result,
		Summary: report.Summary, Entries: report.Entries, Findings: report.Findings,
	}
	if report.Result != capabilitypack.ProjectVerificationFailed {
		return document
	}
	if len(report.Entries) == 0 && len(report.Findings) == 1 && report.Findings[0].Code == string(failurecode.ProjectContractAbsent) {
		document.Error = &failurecode.Error{Code: failurecode.ProjectContractAbsent, Message: "the project has no Pack contract; run packy install <pack> --surface <surface> first"}
	} else {
		document.Error = &failurecode.Error{Code: failurecode.VerificationFailed, Message: "project Pack verification failed; each finding names its remediation"}
	}
	return document
}
