package cli

import (
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
)

const controlledCheckReportSchemaVersion = 1

// controlledCheckReport is the `controlled-check-preview` document of
// `packy check --dry-run --json`, and the preview part of the
// `controlled-check-record` document.
type controlledCheckReport struct {
	SchemaVersion      int                             `json:"schema_version"`
	Report             string                          `json:"report"`
	Pack               string                          `json:"pack"`
	PackVersion        string                          `json:"pack_version"`
	Surface            pack.Surface                    `json:"surface"`
	Scope              lifecycle.ControlledCheckScope  `json:"scope"`
	ProjectDigest      string                          `json:"project_digest,omitempty"`
	Resources          []pack.ResourceIdentity         `json:"resources"`
	ProjectionRevision string                          `json:"projection_revision"`
	AdapterVersion     string                          `json:"adapter_version"`
	HostVersion        string                          `json:"host_version"`
	Instructions       []string                        `json:"instructions"`
	ValidityIdentity   string                          `json:"validity_identity"`
	CurrentEvidence    readiness.ControlledCheckStatus `json:"current_evidence"`
}

// controlledCheckRecordReport is the `controlled-check-record` document of
// `packy check --result --json`: the preview a person approved and the
// evidence recorded for it.
type controlledCheckRecordReport struct {
	controlledCheckReport
	RecordedEvidence readiness.ControlledCheckStatus `json:"recorded_evidence"`
}

func newControlledCheckReport(preview lifecycle.ControlledCheckPreview) controlledCheckReport {
	return controlledCheckReport{
		SchemaVersion: controlledCheckReportSchemaVersion, Report: "controlled-check-preview",
		Pack: preview.Pack, PackVersion: preview.PackVersion, Surface: preview.Surface, Scope: preview.Scope, ProjectDigest: preview.ProjectDigest,
		Resources: preview.Resources, ProjectionRevision: preview.ProjectionRevision, AdapterVersion: preview.AdapterVersion, HostVersion: preview.HostVersion,
		Instructions: preview.Instructions, ValidityIdentity: preview.ValidityIdentity, CurrentEvidence: preview.CurrentEvidence,
	}
}

func newControlledCheckRecordReport(preview lifecycle.ControlledCheckPreview, recorded readiness.ControlledCheckStatus) controlledCheckRecordReport {
	report := newControlledCheckReport(preview)
	report.Report = "controlled-check-record"
	return controlledCheckRecordReport{controlledCheckReport: report, RecordedEvidence: recorded}
}
