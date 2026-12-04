package cli

import (
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
)

const projectStatusSchemaVersion = 6

// projectStatusReport is the `project-status` document of
// `packy status --project --json`.
type projectStatusReport struct {
	SchemaVersion int                       `json:"schema_version"`
	Report        string                    `json:"report"`
	ProjectRoot   string                    `json:"project_root"`
	Packs         []projectPackStatusReport `json:"packs"`
	// Error is present exactly when an unmet --require fails the command.
	Error *failurecode.Error `json:"error,omitempty"`
}

type projectPackStatusReport struct {
	Pack                 lifecycle.ProjectManifestPack          `json:"pack"`
	Surface              pack.Surface                           `json:"surface"`
	Installation         lifecycle.ProjectInstallationState     `json:"installation"`
	Runtime              lifecycle.ProjectRuntimeState          `json:"runtime"`
	RuntimeRequired      bool                                   `json:"runtime_required"`
	RuntimeEffects       []lifecycle.ProjectRuntimeEffectStatus `json:"runtime_effects"`
	Readiness            readiness.ReadinessStatus              `json:"readiness"`
	Conditions           []readiness.ReadinessCondition         `json:"conditions"`
	Projections          []lifecycle.ProjectProjectionStatus    `json:"projections"`
	Blockers             []lifecycle.ProjectInstallBlocker      `json:"blockers"`
	PendingHumanActions  []string                               `json:"pending_human_actions"`
	Evidence             []string                               `json:"evidence"`
	ControlledCheck      readiness.ControlledCheckStatus        `json:"controlled_check"`
	Requirement          string                                 `json:"requirement,omitempty"`
	RequirementSatisfied bool                                   `json:"requirement_satisfied"`
}

func newProjectStatusReport(report lifecycle.ProjectStatusReport) projectStatusReport {
	packs := make([]projectPackStatusReport, 0, len(report.Packs))
	for _, status := range report.Packs {
		packs = append(packs, projectPackStatusReport{
			Pack: status.Pack, Surface: status.Surface, Installation: status.Installation, Runtime: status.Runtime,
			RuntimeRequired: status.RuntimeRequired, RuntimeEffects: status.RuntimeEffects, Readiness: status.Readiness,
			Conditions: status.Conditions, Projections: status.Projections, Blockers: status.Blockers,
			PendingHumanActions: status.PendingHumanActions, Evidence: status.Evidence, ControlledCheck: status.ControlledCheck,
			Requirement: status.Requirement, RequirementSatisfied: status.RequirementSatisfied,
		})
	}
	return projectStatusReport{SchemaVersion: projectStatusSchemaVersion, Report: "project-status", ProjectRoot: report.ProjectRoot, Packs: packs}
}
