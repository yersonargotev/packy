package cli

import (
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/readiness"
)

const projectInstallPreviewSchemaVersion = 6

// projectInstallPreviewReport is the --json document of a project install or
// update preview.
type projectInstallPreviewReport struct {
	ResourceDefinitions []pack.ResourceDefinition           `json:"resource_definitions"`
	SchemaVersion       int                                 `json:"schema_version"`
	Report              string                              `json:"report"`
	DryRun              bool                                `json:"dry_run"`
	ProjectRoot         string                              `json:"project_root"`
	Pack                lifecycle.ProjectManifestPack       `json:"pack"`
	Catalog             *pack.CatalogDisclosure             `json:"catalog,omitempty"`
	Surface             pack.Surface                        `json:"surface"`
	Selection           lifecycle.ProjectSelectionPreview   `json:"selection"`
	Manifest            lifecycle.ProjectContractProposal   `json:"manifest"`
	Lock                lifecycle.ProjectLockProposal       `json:"lock"`
	Notices             lifecycle.ProjectNoticesProposal    `json:"notices"`
	Projections         []lifecycle.ProjectProjectionPlan   `json:"projections"`
	Retirements         []lifecycle.ProjectProjectionPlan   `json:"retirements,omitempty"`
	SensitiveChanges    []lifecycle.ProjectSensitiveChange  `json:"sensitive_changes,omitempty"`
	Requirements        []string                            `json:"requirements"`
	Blockers            []lifecycle.ProjectInstallBlocker   `json:"blockers"`
	Disposition         lifecycle.ProjectInstallDisposition `json:"disposition"`
	Observation         string                              `json:"observation"`
	ExpectedReadiness   readiness.ReadinessStatus           `json:"expected_readiness"`
	Conditions          []readiness.ReadinessCondition      `json:"conditions"`
}

func newProjectInstallPreviewReport(plan lifecycle.ProjectInstallPlan, dryRun bool) projectInstallPreviewReport {
	return projectInstallPreviewReport{
		ResourceDefinitions: plan.ResourceDefinitions, SchemaVersion: projectInstallPreviewSchemaVersion, Report: "project-install-preview", DryRun: dryRun,
		ProjectRoot: plan.ProjectRoot, Pack: plan.Pack, Catalog: plan.Catalog, Surface: plan.Surface, Selection: plan.Selection,
		Manifest: plan.Manifest, Lock: plan.Lock, Notices: plan.Notices, Projections: plan.Projections, Retirements: plan.Retirements,
		SensitiveChanges: plan.SensitiveChanges, Requirements: plan.Requirements, Blockers: plan.Blockers, Disposition: plan.Disposition,
		Observation: plan.Observation, ExpectedReadiness: plan.ExpectedReadiness, Conditions: plan.Conditions,
	}
}

// projectInstallApplyReport is the --json document of a project install or
// update Apply.
type projectInstallApplyReport struct {
	SchemaVersion int                            `json:"schema_version"`
	Report        string                         `json:"report"`
	Status        projectinstall.Status          `json:"status"`
	Observation   string                         `json:"observation"`
	Readiness     readiness.ReadinessStatus      `json:"readiness"`
	Conditions    []readiness.ReadinessCondition `json:"conditions"`
}

func newProjectInstallApplyReport(result projectinstall.Result) projectInstallApplyReport {
	return projectInstallApplyReport{SchemaVersion: 2, Report: "project-install-apply", Status: result.Status, Observation: result.Observation, Readiness: result.Readiness, Conditions: result.Conditions}
}

// projectUninstallPreviewReport is the --json document of a project uninstall
// preview.
type projectUninstallPreviewReport struct {
	SchemaVersion  int                                 `json:"schema_version"`
	Report         string                              `json:"report"`
	DryRun         bool                                `json:"dry_run"`
	ProjectRoot    string                              `json:"project_root"`
	Pack           lifecycle.ProjectManifestPack       `json:"pack"`
	Surface        pack.Surface                        `json:"surface,omitempty"`
	Scope          lifecycle.ProjectUninstallScope     `json:"scope"`
	Force          bool                                `json:"force"`
	Projections    []lifecycle.ProjectProjectionStatus `json:"projections"`
	ForcedRemovals []lifecycle.ProjectProjectionStatus `json:"forced_removals"`
	Contracts      []string                            `json:"contracts"`
	Blockers       []lifecycle.ProjectInstallBlocker   `json:"blockers"`
	Disposition    lifecycle.ProjectInstallDisposition `json:"disposition"`
	Observation    string                              `json:"observation"`
}

func newProjectUninstallPreviewReport(plan lifecycle.ProjectUninstallPlan, dryRun bool) projectUninstallPreviewReport {
	return projectUninstallPreviewReport{
		SchemaVersion: 3, Report: "project-uninstall-preview", DryRun: dryRun, ProjectRoot: plan.ProjectRoot, Pack: plan.Pack,
		Surface: plan.Surface, Scope: plan.Scope, Force: plan.Force, Projections: plan.Projections, ForcedRemovals: plan.ForcedRemovals,
		Contracts: plan.Contracts, Blockers: plan.Blockers, Disposition: plan.Disposition, Observation: plan.Observation,
	}
}

// projectUninstallApplyReport is the --json document of a project uninstall
// Apply.
type projectUninstallApplyReport struct {
	SchemaVersion int                   `json:"schema_version"`
	Report        string                `json:"report"`
	Status        projectinstall.Status `json:"status"`
	Observation   string                `json:"observation"`
}

func newProjectUninstallApplyReport(result projectinstall.Result) projectUninstallApplyReport {
	return projectUninstallApplyReport{SchemaVersion: 2, Report: "project-uninstall-apply", Status: result.Status, Observation: result.Observation}
}
