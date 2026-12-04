package cli

import (
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
)

// projectVerificationReport is the `project-verification` document of
// `packy verify --json`.
type projectVerificationReport struct {
	SchemaVersion int                                    `json:"schema_version"`
	Report        string                                 `json:"report"`
	ProjectRoot   string                                 `json:"project_root"`
	Result        lifecycle.ProjectVerificationResult    `json:"result"`
	Summary       lifecycle.ProjectVerificationSummary   `json:"summary"`
	Entries       []lifecycle.ProjectVerificationEntry   `json:"entries"`
	Findings      []lifecycle.ProjectVerificationFinding `json:"findings"`
	// Error is present exactly when Result is failed.
	Error *failurecode.Error `json:"error,omitempty"`
}

func newProjectVerificationReport(report lifecycle.ProjectVerificationReport) projectVerificationReport {
	document := projectVerificationReport{
		SchemaVersion: 2, Report: "project-verification", ProjectRoot: report.ProjectRoot, Result: report.Result,
		Summary: report.Summary, Entries: report.Entries, Findings: report.Findings,
	}
	if report.Result != lifecycle.ProjectVerificationFailed {
		return document
	}
	if len(report.Entries) == 0 && len(report.Findings) == 1 && report.Findings[0].Code == string(failurecode.ProjectContractAbsent) {
		document.Error = &failurecode.Error{Code: failurecode.ProjectContractAbsent, Message: "the project has no Pack contract; run packy install <pack> --surface <surface> first"}
	} else {
		document.Error = &failurecode.Error{Code: failurecode.VerificationFailed, Message: "project Pack verification failed; each finding names its remediation"}
	}
	return document
}
