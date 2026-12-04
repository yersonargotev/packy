package cli

import (
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
)

// projectActivationPreviewReport is the --json document of a personal
// project activation preview.
type projectActivationPreviewReport struct {
	SchemaVersion         int                                          `json:"schema_version"`
	Report                string                                       `json:"report"`
	DryRun                bool                                         `json:"dry_run"`
	ProjectRoot           string                                       `json:"project_root"`
	Pack                  lifecycle.ProjectManifestPack                `json:"pack"`
	Surface               pack.Surface                                 `json:"surface"`
	RuntimeRequired       bool                                         `json:"runtime_required"`
	Disposition           lifecycle.ProjectActivationDisposition       `json:"disposition"`
	Categories            []lifecycle.ProjectActivationCategoryPreview `json:"categories"`
	SensitiveLockIdentity string                                       `json:"sensitive_lock_identity"`
	RuntimeEffects        []lifecycle.ProjectRuntimeEffectStatus       `json:"runtime_effects"`
	Digest                string                                       `json:"digest"`
	ExpectedReadiness     readiness.ReadinessStatus                    `json:"expected_readiness"`
	Conditions            []readiness.ReadinessCondition               `json:"conditions"`
}

func newProjectActivationPreviewReport(plan lifecycle.ProjectActivationPlan, dryRun bool) projectActivationPreviewReport {
	return projectActivationPreviewReport{
		SchemaVersion: 3, Report: "project-activation-preview", DryRun: dryRun, ProjectRoot: plan.ProjectRoot, Pack: plan.Pack, Surface: plan.Surface,
		RuntimeRequired: plan.RuntimeRequired, Disposition: plan.Disposition, Categories: plan.Categories, SensitiveLockIdentity: plan.SensitiveLockIdentity,
		RuntimeEffects: plan.RuntimeEffects, Digest: plan.Digest, ExpectedReadiness: plan.ExpectedReadiness, Conditions: plan.Conditions,
	}
}

// projectActivationApplyReport is the --json document of a personal project
// activation Apply.
type projectActivationApplyReport struct {
	SchemaVersion int                            `json:"schema_version"`
	Report        string                         `json:"report"`
	Status        string                         `json:"status"`
	Digest        string                         `json:"digest"`
	Readiness     readiness.ReadinessStatus      `json:"readiness"`
	Conditions    []readiness.ReadinessCondition `json:"conditions"`
}

func newProjectActivationApplyReport(result lifecycle.ProjectActivationResult) projectActivationApplyReport {
	return projectActivationApplyReport{SchemaVersion: 2, Report: "project-activation-apply", Status: "active", Digest: result.Digest, Readiness: result.Readiness, Conditions: result.Conditions}
}

// projectDeactivationPreviewReport is the --json document of a personal
// project deactivation preview.
type projectDeactivationPreviewReport struct {
	SensitiveLockIdentity string                                   `json:"sensitive_lock_identity,omitempty"`
	SchemaVersion         int                                      `json:"schema_version"`
	Report                string                                   `json:"report"`
	DryRun                bool                                     `json:"dry_run"`
	ProjectRoot           string                                   `json:"project_root"`
	Pack                  lifecycle.ProjectManifestPack            `json:"pack"`
	Surface               pack.Surface                             `json:"surface"`
	Runtime               lifecycle.ProjectRuntimeState            `json:"runtime"`
	Blockers              []lifecycle.ProjectInstallBlocker        `json:"blockers"`
	Disposition           lifecycle.ProjectDeactivationDisposition `json:"disposition"`
	Digest                string                                   `json:"digest"`
}

func newProjectDeactivationPreviewReport(plan lifecycle.ProjectDeactivationPlan, dryRun bool) projectDeactivationPreviewReport {
	return projectDeactivationPreviewReport{
		SensitiveLockIdentity: plan.SensitiveLockIdentity, SchemaVersion: 3, Report: "project-deactivation-preview", DryRun: dryRun, ProjectRoot: plan.ProjectRoot,
		Pack: plan.Pack, Surface: plan.Surface, Runtime: plan.Runtime, Blockers: plan.Blockers, Disposition: plan.Disposition, Digest: plan.Digest,
	}
}

// projectDeactivationApplyReport is the --json document of a personal project
// deactivation Apply.
type projectDeactivationApplyReport struct {
	SchemaVersion int    `json:"schema_version"`
	Report        string `json:"report"`
	Status        string `json:"status"`
	Digest        string `json:"digest"`
}

func newProjectDeactivationApplyReport(plan lifecycle.ProjectDeactivationPlan) projectDeactivationApplyReport {
	return projectDeactivationApplyReport{SchemaVersion: 2, Report: "project-deactivation-apply", Status: "inactive", Digest: plan.Digest}
}
