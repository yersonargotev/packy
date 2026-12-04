package cli

import (
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectinstall"
)

const projectInstallPreviewSchemaVersion = 6

// projectInstallPreviewReport is the --json document of a project install or
// update preview.
type projectInstallPreviewReport struct {
	ResourceDefinitions []capabilitypack.ResourceDefinition      `json:"resource_definitions"`
	SchemaVersion       int                                      `json:"schema_version"`
	Report              string                                   `json:"report"`
	DryRun              bool                                     `json:"dry_run"`
	ProjectRoot         string                                   `json:"project_root"`
	Pack                capabilitypack.ProjectManifestPack       `json:"pack"`
	Catalog             *capabilitypack.CatalogDisclosure        `json:"catalog,omitempty"`
	Surface             capabilitypack.Surface                   `json:"surface"`
	Selection           capabilitypack.ProjectSelectionPreview   `json:"selection"`
	Manifest            capabilitypack.ProjectContractProposal   `json:"manifest"`
	Lock                capabilitypack.ProjectLockProposal       `json:"lock"`
	Notices             capabilitypack.ProjectNoticesProposal    `json:"notices"`
	Projections         []capabilitypack.ProjectProjectionPlan   `json:"projections"`
	Retirements         []capabilitypack.ProjectProjectionPlan   `json:"retirements,omitempty"`
	SensitiveChanges    []capabilitypack.ProjectSensitiveChange  `json:"sensitive_changes,omitempty"`
	Requirements        []string                                 `json:"requirements"`
	Blockers            []capabilitypack.ProjectInstallBlocker   `json:"blockers"`
	Disposition         capabilitypack.ProjectInstallDisposition `json:"disposition"`
	Observation         string                                   `json:"observation"`
	ExpectedReadiness   capabilitypack.ReadinessStatus           `json:"expected_readiness"`
	Conditions          []capabilitypack.ReadinessCondition      `json:"conditions"`
}

func newProjectInstallPreviewReport(plan capabilitypack.ProjectInstallPlan, dryRun bool) projectInstallPreviewReport {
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
	SchemaVersion int                                 `json:"schema_version"`
	Report        string                              `json:"report"`
	Status        projectinstall.Status               `json:"status"`
	Observation   string                              `json:"observation"`
	Readiness     capabilitypack.ReadinessStatus      `json:"readiness"`
	Conditions    []capabilitypack.ReadinessCondition `json:"conditions"`
}

func newProjectInstallApplyReport(result projectinstall.Result) projectInstallApplyReport {
	return projectInstallApplyReport{SchemaVersion: 2, Report: "project-install-apply", Status: result.Status, Observation: result.Observation, Readiness: result.Readiness, Conditions: result.Conditions}
}

// projectUninstallPreviewReport is the --json document of a project uninstall
// preview.
type projectUninstallPreviewReport struct {
	SchemaVersion  int                                      `json:"schema_version"`
	Report         string                                   `json:"report"`
	DryRun         bool                                     `json:"dry_run"`
	ProjectRoot    string                                   `json:"project_root"`
	Pack           capabilitypack.ProjectManifestPack       `json:"pack"`
	Surface        capabilitypack.Surface                   `json:"surface,omitempty"`
	Scope          capabilitypack.ProjectUninstallScope     `json:"scope"`
	Force          bool                                     `json:"force"`
	Projections    []capabilitypack.ProjectProjectionStatus `json:"projections"`
	ForcedRemovals []capabilitypack.ProjectProjectionStatus `json:"forced_removals"`
	Contracts      []string                                 `json:"contracts"`
	Blockers       []capabilitypack.ProjectInstallBlocker   `json:"blockers"`
	Disposition    capabilitypack.ProjectInstallDisposition `json:"disposition"`
	Observation    string                                   `json:"observation"`
}

func newProjectUninstallPreviewReport(plan capabilitypack.ProjectUninstallPlan, dryRun bool) projectUninstallPreviewReport {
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
