package capabilitypack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

const ProjectStatusSchemaVersion = 6

type ProjectInstallationState string

const (
	ProjectInstallationAbsent    ProjectInstallationState = "absent"
	ProjectInstallationInstalled ProjectInstallationState = "installed"
	ProjectInstallationDrifted   ProjectInstallationState = "drifted"
	ProjectInstallationBlocked   ProjectInstallationState = "blocked"
)

// ProjectUpdateAvailable reports whether an intact installed project Pack is
// older than the reviewed catalog Pack. Blocked or drifted installations must
// be repaired before update can be offered as an applicable action.
func ProjectUpdateAvailable(installation ProjectInstallationState, installedVersion, catalogVersion string) bool {
	return installation == ProjectInstallationInstalled && installedVersion != "" && installedVersion != catalogVersion
}

type ProjectRuntimeState string

const (
	ProjectRuntimeNotRequired     ProjectRuntimeState = "not-required"
	ProjectRuntimePending         ProjectRuntimeState = "pending"
	ProjectRuntimeActive          ProjectRuntimeState = "active"
	ProjectRuntimeInheritedGlobal ProjectRuntimeState = "inherited-global"
	ProjectRuntimeStale           ProjectRuntimeState = "stale"
	ProjectRuntimeOrphaned        ProjectRuntimeState = "orphaned"
	ProjectRuntimeBlocked         ProjectRuntimeState = "blocked"
)

type ProjectRuntimeCoverage string

const (
	ProjectRuntimeCoveragePending          ProjectRuntimeCoverage = "pending"
	ProjectRuntimeCoverageProject          ProjectRuntimeCoverage = "project"
	ProjectRuntimeCoverageInheritedGlobal  ProjectRuntimeCoverage = "inherited-global"
	ProjectRuntimeCoverageGlobalAndProject ProjectRuntimeCoverage = "global-and-project"
	ProjectRuntimeCoverageConflict         ProjectRuntimeCoverage = "conflict"
)

type ProjectRuntimeEffectStatus struct {
	Category      ProjectActivationCategory `json:"category"`
	Resource      ResourceIdentity          `json:"resource"`
	Detail        string                    `json:"detail"`
	Coverage      ProjectRuntimeCoverage    `json:"coverage"`
	GlobalVersion string                    `json:"global_version,omitempty"`
	Conflict      string                    `json:"conflict,omitempty"`
}

type ProjectProjectionStatus struct {
	Resource            ResourceIdentity `json:"resource"`
	Target              string           `json:"target"`
	Mode                string           `json:"mode"`
	Health              string           `json:"health"`
	ObservedFingerprint string           `json:"observed_fingerprint"`
	DesiredFingerprint  string           `json:"desired_fingerprint"`
	OwnerPack           string           `json:"owner_pack"`
	Surface             Surface          `json:"surface"`
}

type JSONProjectPackStatus struct {
	Pack                           ProjectManifestPack          `json:"pack"`
	Surface                        Surface                      `json:"surface"`
	Installation                   ProjectInstallationState     `json:"installation"`
	Runtime                        ProjectRuntimeState          `json:"runtime"`
	RuntimeRequired                bool                         `json:"runtime_required"`
	RuntimeEffects                 []ProjectRuntimeEffectStatus `json:"runtime_effects"`
	Readiness                      ReadinessStatus              `json:"readiness"`
	Conditions                     []ReadinessCondition         `json:"conditions"`
	Projections                    []ProjectProjectionStatus    `json:"projections"`
	Blockers                       []ProjectInstallBlocker      `json:"blockers"`
	PendingHumanActions            []string                     `json:"pending_human_actions"`
	Evidence                       []string                     `json:"evidence"`
	ControlledCheck                ControlledCheckStatus        `json:"controlled_check"`
	ControlledCheckActionAvailable bool                         `json:"-"`
	Requirement                    string                       `json:"requirement,omitempty"`
	RequirementSatisfied           bool                         `json:"requirement_satisfied"`
	readinessObservation           ReadinessObservation
	readinessRevision              string
	controlledCheckObservation     SurfaceInspection
}

type JSONProjectStatusReport struct {
	SchemaVersion int                     `json:"schema_version"`
	Report        string                  `json:"report"`
	ProjectRoot   string                  `json:"project_root"`
	Packs         []JSONProjectPackStatus `json:"packs"`
	// Error is present exactly when an unmet --require fails the command.
	Error *failurecode.Error `json:"error,omitempty"`

	contractAbsent bool
}

// ContractAbsentFinding returns the project verification finding for a report
// that has no Pack to show because the project has no Pack contract.
func (r JSONProjectStatusReport) ContractAbsentFinding() (ProjectVerificationFinding, bool) {
	return projectContractAbsentFinding(), r.contractAbsent && len(r.Packs) == 0
}

type ProjectInspectionScope string

const (
	ProjectInspectionScopeWorkstation ProjectInspectionScope = ""
	ProjectInspectionScopeContract    ProjectInspectionScope = "contract"
)

type ProjectStatusRequest struct {
	ProjectRoot      string
	Contract         projectcontract.Store
	PackID           string
	Surface          Surface
	RequireInstalled bool
	RequireUsable    bool
	PackyHome        string
	Adapters         map[Surface]SurfaceAdapter
	Resolver         ExecutableResolver
	InspectionScope  ProjectInspectionScope
	ObservedAt       time.Time
}

type ProjectInstallation struct {
	Manifest ProjectContractProposal
	Lock     ProjectLockProposal
}

func projectInstallationForPack(installation ProjectInstallation, packID string) ProjectInstallation {
	pack, found := findProjectManifestPack(installation.Manifest.Packs, packID)
	if !found {
		return ProjectInstallation{}
	}
	installation.Manifest.Packs = []ProjectManifestPack{pack}
	installation.Lock = projectLockForPack(installation.Lock, packID)
	return installation
}

func ProjectHasReceipt(contract projectcontract.Store, projectRoot, packID string, surface Surface) (bool, error) {
	lock, found, err := readExistingProjectLock(contract, projectRoot)
	if err != nil || !found {
		return false, err
	}
	return hasProjectReceipt(lock, packID, surface), nil
}

func hasProjectReceipt(lock ProjectLockProposal, packID string, surface Surface) bool {
	return slices.ContainsFunc(lock.Receipts, func(receipt installedPackReceipt) bool {
		return receipt.Pack.ID == packID && receipt.Surface == surface
	})
}

func projectLockForPack(lock ProjectLockProposal, packID string) ProjectLockProposal {
	resources := map[ResourceIdentity]bool{}
	receipts := make([]installedPackReceipt, 0)
	for _, receipt := range lock.Receipts {
		if receipt.Pack.ID == packID {
			receipts = append(receipts, receipt)
			for _, resource := range receipt.Resources {
				resources[resource] = true
			}
		}
	}
	lock.Receipts = receipts
	facts := make([]ResourceClosureFact, 0, len(resources))
	for resource := range resources {
		facts = append(facts, ResourceClosureFact{Resource: resource, Role: ResourceRoleRoot, DependencyChain: []ResourceIdentity{resource}, Requires: []ResourceIdentity{}, Notices: []ResourceIdentity{}})
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].Resource.String() < facts[j].Resource.String() })
	lock.ResourceGraph = ResourceGraph{Resources: facts}
	filterResource := func(identity ResourceIdentity) bool { return resources[identity] }
	bindings := make([]LifecycleBinding, 0, len(lock.Bindings))
	for _, binding := range lock.Bindings {
		if filterResource(ResourceIdentity{Kind: binding.Kind, ID: binding.ID}) {
			bindings = append(bindings, binding)
		}
	}
	lock.Bindings = bindings
	degradations := make([]LifecycleExclusion, 0, len(lock.Degradations))
	for _, degradation := range lock.Degradations {
		identity, err := ParseResourceIdentity(degradation.ID)
		if degradation.ResourceKind == "" || err == nil && filterResource(identity) {
			degradations = append(degradations, degradation)
		}
	}
	lock.Degradations = degradations
	sensitive := make([]ProjectSensitiveDisclosure, 0, len(lock.Sensitive))
	for _, disclosure := range lock.Sensitive {
		if filterResource(disclosure.Resource) || disclosure.Resource == (ResourceIdentity{Kind: "pack", ID: packID}) {
			sensitive = append(sensitive, disclosure)
		}
	}
	lock.Sensitive = sensitive
	projections := make([]ProjectProjectionPlan, 0, len(lock.Projections))
	for _, projection := range lock.Projections {
		if projectProjectionOwnedByPack(projection, packID) {
			projections = append(projections, projection)
		}
	}
	lock.Projections = projections
	return lock
}

func projectReceiptResources(lock ProjectLockProposal, packID string, surface Surface) []ResourceIdentity {
	resources := map[ResourceIdentity]bool{}
	for _, receipt := range lock.Receipts {
		if receipt.Pack.ID != packID || receipt.Surface != surface {
			continue
		}
		for _, resource := range receipt.Resources {
			resources[resource] = true
		}
	}
	result := make([]ResourceIdentity, 0, len(resources))
	for resource := range resources {
		result = append(result, resource)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].String() < result[j].String() })
	return result
}

func projectProjectionOwnedByPack(projection ProjectProjectionPlan, packID string) bool {
	return projection.OwnerPack == packID
}

type projectManifestDocument struct {
	SchemaVersion int                           `json:"schema_version"`
	Packs         []projectManifestPackDocument `json:"packs"`
}

type projectManifestPackDocument struct {
	ID             string                 `json:"id"`
	SurfaceIntents []ProjectSurfaceIntent `json:"surface_intents"`
}

var projectDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// LoadProjectInstallation interprets the supported self-contained project
// contract without consulting Packy's catalog, network, or personal state.
func LoadProjectInstallation(contract projectcontract.Store, projectRoot string) (ProjectInstallation, error) {
	manifestInfo, err := contract.Stat(projectRoot, projectcontract.Manifest)
	if err != nil {
		return ProjectInstallation{}, fmt.Errorf("inspect project manifest: %w", err)
	}
	if !manifestInfo.Exists {
		return ProjectInstallation{}, failurecode.Error{Code: failurecode.NotInstalled, Message: "project has no packy.json"}
	}
	if !manifestInfo.Regular {
		return ProjectInstallation{}, errors.New("project manifest is not a regular file")
	}
	manifestData, err := contract.Read(projectRoot, projectcontract.Manifest)
	if err != nil {
		return ProjectInstallation{}, fmt.Errorf("read project manifest: %w", err)
	}
	var document projectManifestDocument
	if err := strictDecode(manifestData, &document); err != nil {
		return ProjectInstallation{}, fmt.Errorf("decode project manifest: %w", err)
	}
	if document.SchemaVersion != projectManifestSchemaVersion {
		return ProjectInstallation{}, errors.New("project manifest schema or minimum Packy capability is unsupported")
	}
	packs := make([]ProjectManifestPack, 0, len(document.Packs))
	for _, persisted := range document.Packs {
		packs = append(packs, deriveProjectManifestPack(ProjectManifestPack{ID: persisted.ID, SurfaceIntents: persisted.SurfaceIntents}))
	}
	manifest := ProjectContractProposal{Path: "packy.json", SchemaVersion: document.SchemaVersion, Packs: packs}
	lock, exists, err := readExistingProjectLock(contract, projectRoot)
	if err != nil {
		return ProjectInstallation{}, err
	}
	if !exists {
		return ProjectInstallation{}, errors.New("project lock is missing")
	}
	if err := validateProjectInstallation(manifest, lock); err != nil {
		return ProjectInstallation{}, err
	}
	return ProjectInstallation{Manifest: manifest, Lock: lock}, nil
}

func InspectProjectStatus(ctx context.Context, request ProjectStatusRequest) (JSONProjectStatusReport, error) {
	report := JSONProjectStatusReport{SchemaVersion: ProjectStatusSchemaVersion, Report: "project-status", ProjectRoot: "<project-root>", Packs: []JSONProjectPackStatus{}}
	if request.Surface != "" {
		if err := ValidateSurface(request.Surface); err != nil {
			return report, err
		}
	}
	if request.PackyHome != "" {
		if err := CheckInterruptedProjectApply(request.PackyHome, request.ProjectRoot); err != nil {
			return report, err
		}
	}
	manifestMissing, lockMissing, err := projectContractMissing(request.Contract, request.ProjectRoot)
	if err != nil {
		return report, err
	}
	if manifestMissing && lockMissing {
		report.contractAbsent = true
		if request.PackID != "" && request.Surface != "" {
			requirement, requirementSatisfied := "", true
			if request.RequireInstalled {
				requirement, requirementSatisfied = "installed", false
			}
			if request.RequireUsable {
				requirement, requirementSatisfied = "usable", false
			}
			runtime := ProjectRuntimePending
			version := ""
			var catalogRef CatalogRef
			pendingActions := []string{}
			effects := []ProjectRuntimeEffectStatus{}
			blockers := []ProjectInstallBlocker{}
			if request.PackyHome != "" {
				document, exists, loadErr := loadProjectActivationDocumentForSurface(request.PackyHome, request.ProjectRoot, request.PackID, request.Surface)
				if loadErr != nil {
					return report, loadErr
				}
				if exists {
					if document.State.PackID != request.PackID {
						return report, fmt.Errorf("personal project activation belongs to capability pack %q, not %q", document.State.PackID, request.PackID)
					}
					version = document.State.Version
					catalogRef = document.State.CatalogRef
					runtime = ProjectRuntimeOrphaned
					for _, receipt := range document.Receipts {
						for _, detail := range receipt.Details {
							effects = append(effects, ProjectRuntimeEffectStatus{Category: receipt.Category, Resource: detail.Resource, Detail: detail.Detail, Coverage: ProjectRuntimeCoverageProject})
						}
					}
					pendingActions = append(pendingActions, fmt.Sprintf("packy deactivate %s --surface %s --project", request.PackID, request.Surface))
				}
			}
			readiness, conditions := evaluateReadiness(readinessEvaluation{
				Pack:    Pack{ID: request.PackID, Version: version, ReadinessObligations: []ReadinessObligation{}},
				Surface: request.Surface, Scope: ReadinessScopeProject, Revision: "project-installation-absent", ObservedAt: request.ObservedAt,
			})
			report.Packs = append(report.Packs, JSONProjectPackStatus{
				Pack:    ProjectManifestPack{ID: request.PackID, Version: version, CatalogRef: catalogRef, Surfaces: []Surface{request.Surface}, Selection: ResourceSelection{Roots: []ResourceIdentity{}}, Aliases: []SurfaceAlias{}},
				Surface: request.Surface, Installation: ProjectInstallationAbsent, Runtime: runtime, RuntimeRequired: len(effects) > 0,
				RuntimeEffects: effects, Readiness: readiness, Conditions: conditions, Projections: []ProjectProjectionStatus{}, Blockers: blockers, PendingHumanActions: sortedUnique(pendingActions), Evidence: []string{}, Requirement: requirement, RequirementSatisfied: requirementSatisfied,
				readinessRevision: "project-installation-absent",
			})
		} else if request.PackyHome != "" {
			orphaned, orphanErr := inspectOrphanedProjectActivations(ctx, request, nil)
			if orphanErr != nil {
				return report, orphanErr
			}
			report.Packs = append(report.Packs, orphaned...)
		}
		return report, nil
	}
	if manifestMissing || lockMissing {
		return report, errors.New("project installation is incomplete: packy.json and packy.lock.json must either both exist or both be absent")
	}
	installation, err := LoadProjectInstallation(request.Contract, request.ProjectRoot)
	if err != nil {
		return report, err
	}
	manifestBytes, err := marshalProjectManifest(installation.Manifest)
	if err != nil {
		return report, err
	}
	actualManifest, readErr := request.Contract.Read(request.ProjectRoot, projectcontract.Manifest)
	manifestHealthy := readErr == nil && string(actualManifest) == string(manifestBytes)
	for _, pack := range installation.Manifest.Packs {
		packLock := projectLockForPack(installation.Lock, pack.ID)
		for _, surface := range pack.Surfaces {
			surfacePack := pack
			for _, intent := range projectSurfaceIntents(pack) {
				if intent.Surface == surface {
					surfacePack.Version = intent.Version
					break
				}
			}
			if request.PackID != "" && request.PackID != pack.ID {
				continue
			}
			if request.Surface != "" && request.Surface != surface {
				continue
			}
			adapter := request.Adapters[surface]
			if adapter == nil {
				return report, fmt.Errorf("project installation inspection does not support CLI surface %q", surface)
			}
			repair := projectRepairCommand(pack.ID, surface)
			contractHealthy, contractBlockers, inspectErr := inspectOfflineProjectFiles(request.Contract, request.ProjectRoot, installation, repair)
			if inspectErr != nil {
				return report, inspectErr
			}
			scopedInstallation := projectInstallationForPack(installation, pack.ID)
			readinessPack := projectReadinessPack(packLock, surface, surfacePack)
			resolutions, unobservedRequirements := observeProjectRequirements(ctx, readinessPack.Requires.Tools, request.Resolver)
			observation, inspectErr := inspectSurface(ctx, adapter, SurfaceTransition{
				ProjectRoot: request.ProjectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionPresent, ProjectInspectionScope: request.InspectionScope, ResolvedExecutables: resolutions, ObservedAt: request.ObservedAt,
			})
			if inspectErr != nil {
				return report, inspectErr
			}
			projections, inspectErr := projectProjectionStatusesFromObservation(request.ProjectRoot, installation.Lock, observation, surface, pack.ID, request.InspectionScope)
			if inspectErr != nil {
				return report, inspectErr
			}
			blockers := append([]ProjectInstallBlocker{}, contractBlockers...)
			blockers = append(blockers, projectCompositionBlockers(skillDiscoveryBlockers(observation.SkillDiscovery))...)
			for _, resolution := range resolutions {
				if !resolution.Available {
					blockers = append(blockers, ProjectInstallBlocker{Code: "external_requirement_missing", Detail: "required executable " + resolution.Tool + " is missing", Remediation: "install the required executable and rerun project status"})
				}
			}
			noticeHealthy, noticeBlockers, inspectErr := inspectProjectNoticeFile(request.Contract, request.ProjectRoot, installation, pack.ID, surface)
			if inspectErr != nil {
				return report, inspectErr
			}
			blockers = append(blockers, noticeBlockers...)
			state := ProjectInstallationInstalled
			if !manifestHealthy {
				state = ProjectInstallationBlocked
				blockers = append(blockers, ProjectInstallBlocker{Code: "manifest_lock_mismatch", Target: "packy.json", Detail: "the human manifest does not match the exact generated lock", Remediation: repair})
			} else if !contractHealthy || !noticeHealthy {
				state = ProjectInstallationDrifted
			}
			for _, projection := range projections {
				if projection.Health != "verified" && state == ProjectInstallationInstalled {
					state = ProjectInstallationDrifted
				}
				if projection.Health != "verified" {
					blockers = append(blockers, ProjectInstallBlocker{Code: "project_drift", Resource: projection.Resource, Target: projection.Target, Detail: "the installed project projection is " + projection.Health, Remediation: projectTargetRepair(request.ProjectRoot, projection.Target, repair)})
				}
			}
			sort.Slice(blockers, func(i, j int) bool {
				if blockers[i].Code != blockers[j].Code {
					return blockers[i].Code < blockers[j].Code
				}
				return blockers[i].Target < blockers[j].Target
			})
			categories := projectActivationCategories(packLock, surface)
			runtimeRequired := len(categories) != 0
			controlledCheck := ControlledCheckStatus{State: ControlledCheckUnknown}
			if request.PackyHome != "" && state == ProjectInstallationInstalled {
				projectDigest, digestErr := projectActivationRootDigest(request.ProjectRoot)
				if digestErr != nil {
					return report, digestErr
				}
				identity := controlledCheckIdentityFor(readinessPack, surface, ControlledCheckProject, projectDigest, projectReceiptResources(installation.Lock, pack.ID, surface), observation, normalizedControlledCheckDescriptor(surface, observation.ControlledCheck))
				controlledCheck, inspectErr = NewFileControlledCheckStore(request.PackyHome).Status(ctx, identity)
				if inspectErr != nil {
					return report, inspectErr
				}
			}
			readiness, conditions := evaluateReadiness(readinessEvaluation{
				Pack: readinessPack, Surface: surface, Scope: ReadinessScopeProject,
				Projections: projectReadinessProjections(projections, state), Resolutions: resolutions, UnobservedRequirements: unobservedRequirements, Observation: observation.Readiness, Revision: observation.Revision, ObservedAt: request.ObservedAt,
				ControlledCheck: &controlledCheck,
			})
			runtime := ProjectRuntimeNotRequired
			effects := pendingProjectRuntimeEffects(categories)
			if runtimeRequired {
				runtime, effects = projectPersonalRuntimeStatus(ctx, adapter, request.PackyHome, request.ProjectRoot, surfacePack, surface, state, packLock, categories)
			}
			status := JSONProjectPackStatus{Pack: surfacePack, Surface: surface, Installation: state, Runtime: runtime, RuntimeRequired: runtimeRequired, RuntimeEffects: effects, Readiness: readiness, Conditions: conditions, Projections: projections, Blockers: blockers, PendingHumanActions: append([]string{}, observation.Readiness.PendingHumanActions...), Evidence: append([]string{}, observation.Readiness.Evidence...), ControlledCheck: controlledCheck, ControlledCheckActionAvailable: controlledCheckActionAvailable(readiness, conditions), RequirementSatisfied: true, readinessObservation: observation.Readiness, readinessRevision: observation.Revision, controlledCheckObservation: SurfaceInspection{Projections: observation.Projections, SkillDiscovery: observation.SkillDiscovery, ControlledCheck: observation.ControlledCheck}}
			switch runtime {
			case ProjectRuntimePending, ProjectRuntimeStale:
				if runtimeRequired {
					status.PendingHumanActions = append(status.PendingHumanActions, fmt.Sprintf("packy activate %s --surface %s --project", pack.ID, surface))
				}
			case ProjectRuntimeBlocked:
				status.PendingHumanActions = append(status.PendingHumanActions, fmt.Sprintf("packy deactivate %s --surface %s --project", pack.ID, surface))
			}
			for _, action := range []string{unsafeProjectTargetRepair(repair), repair} {
				if slices.ContainsFunc(blockers, func(blocker ProjectInstallBlocker) bool { return blocker.Remediation == action }) {
					status.PendingHumanActions = append(status.PendingHumanActions, action)
					break
				}
			}
			status.PendingHumanActions = sortedUnique(status.PendingHumanActions)
			if request.RequireInstalled {
				status.Requirement = "installed"
				status.RequirementSatisfied = state == ProjectInstallationInstalled
			}
			if request.RequireUsable {
				status.Requirement = "usable"
				status.RequirementSatisfied = state == ProjectInstallationInstalled && readiness.SatisfiesUsable() && (!runtimeRequired || runtime == ProjectRuntimeActive)
			}
			report.Packs = append(report.Packs, status)
		}
	}
	if request.PackyHome != "" {
		seen := make(map[string]bool, len(report.Packs))
		for _, status := range report.Packs {
			seen[status.Pack.ID+"\x00"+string(status.Surface)] = true
		}
		personalStatuses, personalErr := inspectOrphanedProjectActivations(ctx, request, seen)
		if personalErr != nil {
			return report, personalErr
		}
		for _, status := range personalStatuses {
			key := status.Pack.ID + "\x00" + string(status.Surface)
			if !seen[key] && (request.PackID == "" || request.PackID == status.Pack.ID) && (request.Surface == "" || request.Surface == status.Surface) {
				report.Packs = append(report.Packs, status)
				seen[key] = true
			}
		}
	}
	if len(report.Packs) == 0 {
		return report, fmt.Errorf("pack %q on %s is not declared by this project installation", request.PackID, request.Surface)
	}
	return report, nil
}

func projectReadinessPack(lock ProjectLockProposal, surface Surface, installed ProjectManifestPack) Pack {
	for _, receipt := range lock.Receipts {
		if receipt.Surface == surface {
			return Pack{ID: installed.ID, Version: installed.Version, ReadinessObligations: append([]ReadinessObligation(nil), receipt.ReadinessObligations...), Requires: Requirements{Tools: append([]string(nil), receipt.ExternalRequirements...)}}
		}
	}
	return Pack{ID: installed.ID, Version: installed.Version, ReadinessObligations: []ReadinessObligation{}, Requires: Requirements{Tools: []string{}}}
}

func observeProjectRequirements(ctx context.Context, requirements []string, resolver ExecutableResolver) ([]ExecutableResolution, []string) {
	resolutions := make([]ExecutableResolution, 0, len(requirements))
	unobserved := make([]string, 0)
	for _, tool := range requirements {
		if resolver == nil {
			unobserved = append(unobserved, tool)
			continue
		}
		resolution, err := resolver.Resolve(ctx, tool)
		if err != nil {
			unobserved = append(unobserved, tool)
			continue
		}
		resolution.Tool = tool
		if resolution.Precondition == "" {
			resolution.Precondition = resolutionFingerprint(resolution)
		}
		resolutions = append(resolutions, resolution)
	}
	return resolutions, unobserved
}

func inspectOrphanedProjectActivations(ctx context.Context, request ProjectStatusRequest, excluded map[string]bool) ([]JSONProjectPackStatus, error) {
	directory, err := projectActivationDirectory(request.PackyHome, request.ProjectRoot)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return []JSONProjectPackStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	statuses := make([]JSONProjectPackStatus, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "state-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(directory, entry.Name()))
		if readErr != nil {
			return nil, readErr
		}
		var candidate projectActivationDocument
		if strictDecode(data, &candidate) != nil {
			continue
		}
		surface := candidate.State.Surface
		if err := ValidateSurface(surface); err != nil {
			return nil, err
		}
		if request.PackID != "" && request.PackID != candidate.State.PackID {
			continue
		}
		if request.Surface != "" && request.Surface != surface {
			continue
		}
		if excluded[candidate.State.PackID+"\x00"+string(surface)] {
			continue
		}
		document, exists, loadErr := loadProjectActivationDocumentForSurface(request.PackyHome, request.ProjectRoot, candidate.State.PackID, surface)
		if loadErr != nil {
			return nil, loadErr
		}
		if !exists || !document.State.Active {
			continue
		}
		status, inspectErr := inspectOrphanedProjectActivationDocument(ctx, request, document)
		if inspectErr != nil {
			return nil, inspectErr
		}
		statuses = append(statuses, status)
	}
	sort.Slice(statuses, func(i, j int) bool {
		if statuses[i].Pack.ID != statuses[j].Pack.ID {
			return statuses[i].Pack.ID < statuses[j].Pack.ID
		}
		return statuses[i].Surface < statuses[j].Surface
	})
	return statuses, nil
}

func inspectOrphanedProjectActivationDocument(ctx context.Context, request ProjectStatusRequest, document projectActivationDocument) (JSONProjectPackStatus, error) {
	runtime := ProjectRuntimeOrphaned
	effects := []ProjectRuntimeEffectStatus{}
	for _, receipt := range document.Receipts {
		for _, detail := range receipt.Details {
			effects = append(effects, ProjectRuntimeEffectStatus{Category: receipt.Category, Resource: detail.Resource, Detail: detail.Detail, Coverage: ProjectRuntimeCoverageProject})
		}
	}
	blockers := []ProjectInstallBlocker{}
	readiness, conditions := evaluateReadiness(readinessEvaluation{
		Pack: Pack{ID: document.State.PackID, Version: document.State.Version, ReadinessObligations: []ReadinessObligation{}}, Surface: document.State.Surface,
		Scope: ReadinessScopeProject, Revision: "project-installation-absent", ObservedAt: request.ObservedAt,
	})
	return JSONProjectPackStatus{
		Pack:    ProjectManifestPack{ID: document.State.PackID, Version: document.State.Version, CatalogRef: document.State.CatalogRef, Surfaces: []Surface{document.State.Surface}, Selection: ResourceSelection{Roots: []ResourceIdentity{}}, Aliases: []SurfaceAlias{}},
		Surface: document.State.Surface, Installation: ProjectInstallationAbsent, Runtime: runtime, RuntimeRequired: len(effects) > 0, RuntimeEffects: effects,
		Readiness: readiness, Conditions: conditions, Projections: []ProjectProjectionStatus{}, Blockers: blockers,
		PendingHumanActions: []string{fmt.Sprintf("packy deactivate %s --surface %s --project", document.State.PackID, document.State.Surface)}, Evidence: []string{}, Requirement: orphanedProjectRequirement(request), RequirementSatisfied: !request.RequireInstalled && !request.RequireUsable,
		readinessRevision: "project-installation-absent",
	}, nil
}

func orphanedProjectRequirement(request ProjectStatusRequest) string {
	if request.RequireUsable {
		return "usable"
	}
	if request.RequireInstalled {
		return "installed"
	}
	return ""
}

func (f Facade) InspectProjectStatus(ctx context.Context, request ProjectStatusRequest) (JSONProjectStatusReport, error) {
	request.ObservedAt, request.Contract = f.observationTime(), f.contract
	report, err := InspectProjectStatus(ctx, request)
	if err != nil {
		return report, err
	}
	installation, installationErr := LoadProjectInstallation(f.contract, request.ProjectRoot)
	catalogAvailable := make(map[string]bool, len(report.Packs))
	for i := range report.Packs {
		status := &report.Packs[i]
		var pack Pack
		ref := status.Pack.CatalogRef
		if status.Pack.Version != "" {
			if installationErr == nil {
				if installed := projectReceiptCatalogRef(installation.Lock, status.Pack.ID, status.Surface); installed != (CatalogRef{}) {
					ref = installed
					status.Pack.CatalogRef = installed
				}
			}
			if !f.catalogRegistered(ref.Repository) {
				return report, unregisteredCatalogError(status.Pack.ID, ref.Repository)
			}
			pack, err = f.catalog.resolveIntentPackAt(ctx, status.Pack.ID, status.Pack.Version, ref)
		} else {
			pack, err = f.catalog.Show(ctx, status.Pack.ID)
		}
		if err != nil {
			// The installed receipt remains authoritative when the reviewed
			// catalog is unavailable. Project status must stay inspectable
			// offline; catalog-backed requirement evidence is additive.
			continue
		}
		catalogAvailable[status.Pack.ID+"\x00"+string(status.Surface)] = true
		if store := f.controlledCheckStore(request.PackyHome); store != nil && installationErr == nil && status.Installation == ProjectInstallationInstalled {
			digest, digestErr := projectActivationRootDigest(request.ProjectRoot)
			if digestErr != nil {
				return report, digestErr
			}
			identity := controlledCheckIdentityFor(pack, status.Surface, ControlledCheckProject, digest, projectReceiptResources(installation.Lock, status.Pack.ID, status.Surface), status.controlledCheckObservation, normalizedControlledCheckDescriptor(status.Surface, status.controlledCheckObservation.ControlledCheck))
			status.ControlledCheck, err = store.Status(ctx, identity)
			if err != nil {
				return report, err
			}
		} else {
			status.ControlledCheck = ControlledCheckStatus{State: ControlledCheckUnknown}
		}
		resolutions, resolveErr := f.resolveExecutables(ctx, pack, status.Surface, false)
		unobservedRequirements := []string{}
		if resolveErr != nil {
			status.Blockers = append(status.Blockers, ProjectInstallBlocker{
				Code: "external_requirement_unobservable", Detail: resolveErr.Error(),
				Remediation: "configure executable inspection and rerun project status",
			})
			unobservedRequirements = append(unobservedRequirements, pack.Requires.Tools...)
			resolutions = nil
		}
		status.Readiness, status.Conditions = evaluateReadiness(readinessEvaluation{
			Pack: pack, Surface: status.Surface, Scope: ReadinessScopeProject,
			Projections: projectReadinessProjections(status.Projections, status.Installation), Resolutions: resolutions, UnobservedRequirements: unobservedRequirements,
			Observation: status.readinessObservation, Revision: status.readinessRevision, ObservedAt: request.ObservedAt, ControlledCheck: &status.ControlledCheck,
		})
		status.ControlledCheckActionAvailable = controlledCheckActionAvailable(status.Readiness, status.Conditions)
		if request.RequireUsable {
			status.RequirementSatisfied = status.Installation == ProjectInstallationInstalled && status.Readiness.SatisfiesUsable() && (!status.RuntimeRequired || status.Runtime == ProjectRuntimeActive || status.Runtime == ProjectRuntimeInheritedGlobal)
		}
	}
	if f.activation == nil || f.activation.store == nil {
		return report, nil
	}
	hasInstalledRuntime := false
	for _, status := range report.Packs {
		hasInstalledRuntime = hasInstalledRuntime || status.Installation != ProjectInstallationAbsent && status.RuntimeRequired
	}
	if !hasInstalledRuntime {
		return report, nil
	}
	installation, err = LoadProjectInstallation(f.contract, request.ProjectRoot)
	if err != nil {
		return report, err
	}
	for i := range report.Packs {
		status := &report.Packs[i]
		if !status.RuntimeRequired || status.Installation != ProjectInstallationInstalled {
			continue
		}
		if !catalogAvailable[status.Pack.ID+"\x00"+string(status.Surface)] {
			continue
		}
		composition, composeErr := f.composeProjectRuntime(ctx, projectInstallationForPack(installation, status.Pack.ID), status.Surface)
		if composeErr != nil {
			return report, composeErr
		}
		personalRuntime := status.Runtime
		personalCoverage := make(map[string]ProjectRuntimeCoverage, len(status.RuntimeEffects))
		for _, effect := range status.RuntimeEffects {
			personalCoverage[projectRuntimeDisclosureKey(effect.Category, effect.Resource, effect.Detail)] = effect.Coverage
		}
		status.RuntimeEffects = composition.effects
		for j := range status.RuntimeEffects {
			effect := &status.RuntimeEffects[j]
			coverage := personalCoverage[projectRuntimeDisclosureKey(effect.Category, effect.Resource, effect.Detail)]
			if effect.Coverage == ProjectRuntimeCoverageInheritedGlobal && coverage == ProjectRuntimeCoverageProject {
				effect.Coverage = ProjectRuntimeCoverageGlobalAndProject
			} else if effect.Coverage == ProjectRuntimeCoveragePending && coverage == ProjectRuntimeCoverageProject {
				effect.Coverage = ProjectRuntimeCoverageProject
			}
		}
		status.Runtime = personalRuntime
		if composition.conflict {
			status.Runtime = ProjectRuntimeBlocked
			status.Blockers = append(status.Blockers, ProjectInstallBlocker{Code: "activation_scope_conflict", Detail: composition.conflictDetail, Remediation: "deactivate the incompatible global contribution or align the global and project contracts"})
		} else if personalRuntime != ProjectRuntimeBlocked && personalRuntime != ProjectRuntimeStale {
			status.Runtime = composedProjectRuntimeState(status.RuntimeEffects)
		}
		activateCommand := fmt.Sprintf("packy activate %s --surface %s --project", status.Pack.ID, status.Surface)
		deactivateCommand := fmt.Sprintf("packy deactivate %s --surface %s --project", status.Pack.ID, status.Surface)
		pendingActions := make([]string, 0, len(status.PendingHumanActions)+1)
		for _, action := range status.PendingHumanActions {
			if action != activateCommand && action != deactivateCommand {
				pendingActions = append(pendingActions, action)
			}
		}
		switch {
		case composition.conflict:
			pendingActions = append(pendingActions, fmt.Sprintf("packy deactivate %s --surface %s", status.Pack.ID, status.Surface))
		case personalRuntime == ProjectRuntimeBlocked:
			pendingActions = append(pendingActions, deactivateCommand)
		case status.Runtime == ProjectRuntimePending || status.Runtime == ProjectRuntimeStale:
			pendingActions = append(pendingActions, activateCommand)
		}
		status.PendingHumanActions = sortedUnique(pendingActions)
		if request.RequireUsable {
			status.RequirementSatisfied = status.Installation == ProjectInstallationInstalled && status.Readiness.SatisfiesUsable() && (status.Runtime == ProjectRuntimeActive || status.Runtime == ProjectRuntimeInheritedGlobal)
		}
	}
	return report, nil
}

func projectReadinessProjections(values []ProjectProjectionStatus, installation ProjectInstallationState) []ProjectionStatus {
	result := make([]ProjectionStatus, 0, len(values)+1)
	for _, value := range values {
		result = append(result, ProjectionStatus{
			ID: value.Resource.String(), Target: value.Target, Health: ProjectionHealth(value.Health),
			ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint,
		})
	}
	if installation != ProjectInstallationInstalled {
		health := ProjectionDrifted
		if installation == ProjectInstallationAbsent {
			health = ProjectionMissing
		}
		result = append(result, ProjectionStatus{ID: "project-installation", Health: health})
	}
	return result
}

func pendingProjectRuntimeEffects(categories []ProjectActivationCategoryPreview) []ProjectRuntimeEffectStatus {
	result := make([]ProjectRuntimeEffectStatus, 0)
	for _, category := range categories {
		for _, detail := range category.Details {
			result = append(result, ProjectRuntimeEffectStatus{Category: category.Kind, Resource: detail.Resource, Detail: detail.Detail, Coverage: ProjectRuntimeCoveragePending})
		}
	}
	return result
}

func projectProjectionStatusesFromObservation(projectRoot string, lock ProjectLockProposal, observation SurfaceInspection, surface Surface, packID string, inspectionScope ProjectInspectionScope) ([]ProjectProjectionStatus, error) {
	observed := make(map[ResourceIdentity]ObservedProjection, len(observation.Projections))
	for _, projection := range observation.Projections {
		resource, err := ParseResourceIdentity(projection.ID)
		if err != nil {
			return nil, fmt.Errorf("project projection identity: %w", err)
		}
		observed[resource] = projection
	}
	statuses := make([]ProjectProjectionStatus, 0, len(lock.Projections))
	for _, locked := range lock.Projections {
		if locked.OwnerPack != packID || locked.Surface != surface {
			continue
		}
		projection, ok := observed[locked.Resource]
		if !ok {
			return nil, fmt.Errorf("project adapter omitted locked projection %s (observed %d projections)", locked.Resource, len(observed))
		}
		target, err := RelativeProjectTarget(projectRoot, projection.Action.Target)
		if err != nil {
			return nil, err
		}
		if filepath.Clean(filepath.FromSlash(locked.Target)) != filepath.Clean(target) {
			return nil, fmt.Errorf("project lock projection %s target %q does not match the re-derived target %q", locked.Resource, locked.Target, filepath.ToSlash(target))
		}
		health := "missing"
		if projection.Exists {
			health = "drifted"
			modeMatches := true
			if inspectionScope == ProjectInspectionScopeContract {
				info, statErr := os.Lstat(projection.Action.Target)
				if statErr != nil {
					return nil, statErr
				}
				modeMatches = uint32(info.Mode().Perm()) == locked.FileMode
			}
			if projection.ObservedFingerprint == locked.DesiredFingerprint && modeMatches && validateProjectTargetPath(projectRoot, projection.Action.Target) == nil {
				health = "verified"
			}
		}
		statuses = append(statuses, ProjectProjectionStatus{
			Resource: locked.Resource, Target: locked.Target, Mode: locked.Mode, Health: health,
			ObservedFingerprint: projection.ObservedFingerprint, DesiredFingerprint: locked.DesiredFingerprint, OwnerPack: locked.OwnerPack, Surface: locked.Surface,
		})
	}
	sort.Slice(statuses, func(i, j int) bool {
		if statuses[i].Target != statuses[j].Target {
			return statuses[i].Target < statuses[j].Target
		}
		return statuses[i].Resource.String() < statuses[j].Resource.String()
	})
	return statuses, nil
}

func projectPersonalRuntimeStatus(ctx context.Context, adapter SurfaceAdapter, packyHome, projectRoot string, pack ProjectManifestPack, surface Surface, installation ProjectInstallationState, lock ProjectLockProposal, categories []ProjectActivationCategoryPreview) (ProjectRuntimeState, []ProjectRuntimeEffectStatus) {
	effects := pendingProjectRuntimeEffects(categories)
	if installation != ProjectInstallationInstalled {
		return ProjectRuntimeBlocked, effects
	}
	if packyHome == "" {
		return ProjectRuntimePending, effects
	}
	document, exists, err := loadProjectActivationDocumentForSurface(packyHome, projectRoot, pack.ID, surface)
	if err != nil {
		return ProjectRuntimeBlocked, effects
	}
	state := document.State
	if !exists || !state.Active {
		return ProjectRuntimePending, effects
	}
	if state.PackID != pack.ID || state.Version != pack.Version || state.Surface != surface || state.SensitiveLockIdentity != projectSensitiveLockIdentity(lock, categories) {
		return ProjectRuntimeStale, effects
	}
	approved := map[string]bool{}
	for _, receipt := range document.Receipts {
		for _, detail := range receipt.Details {
			approved[projectRuntimeDisclosureKey(receipt.Category, detail.Resource, detail.Detail)] = true
		}
	}
	matched := 0
	for i := range effects {
		key := projectRuntimeDisclosureKey(effects[i].Category, effects[i].Resource, effects[i].Detail)
		if approved[key] {
			effects[i].Coverage = ProjectRuntimeCoverageProject
			matched++
		}
	}
	if matched != len(approved) {
		return ProjectRuntimeStale, pendingProjectRuntimeEffects(categories)
	}
	if matched == len(effects) {
		return ProjectRuntimeActive, effects
	}
	return ProjectRuntimePending, effects
}

func composedProjectRuntimeState(effects []ProjectRuntimeEffectStatus) ProjectRuntimeState {
	hasProject := false
	for _, effect := range effects {
		switch effect.Coverage {
		case ProjectRuntimeCoveragePending:
			return ProjectRuntimePending
		case ProjectRuntimeCoverageProject, ProjectRuntimeCoverageGlobalAndProject:
			hasProject = true
		}
	}
	if hasProject {
		return ProjectRuntimeActive
	}
	return ProjectRuntimeInheritedGlobal
}

func projectRuntimePendingCategories(categories []ProjectActivationCategoryPreview, effects []ProjectRuntimeEffectStatus) []ProjectActivationCategoryPreview {
	pending := map[string]bool{}
	for _, effect := range effects {
		if effect.Coverage == ProjectRuntimeCoveragePending {
			pending[projectRuntimeDisclosureKey(effect.Category, effect.Resource, effect.Detail)] = true
		}
	}
	result := make([]ProjectActivationCategoryPreview, 0, len(categories))
	for _, category := range categories {
		filtered := ProjectActivationCategoryPreview{Kind: category.Kind, ApprovalRequired: category.ApprovalRequired}
		for _, detail := range category.Details {
			if pending[projectRuntimeDisclosureKey(category.Kind, detail.Resource, detail.Detail)] {
				filtered.Details = append(filtered.Details, detail)
			}
		}
		if len(filtered.Details) > 0 {
			result = append(result, filtered)
		}
	}
	return result
}

// projectContractMissing counts a link or directory at the manifest or lock
// path as present.
func projectContractMissing(contract projectcontract.Store, projectRoot string) (manifestMissing, lockMissing bool, err error) {
	manifest, err := contract.Stat(projectRoot, projectcontract.Manifest)
	if err != nil {
		return false, false, err
	}
	lock, err := contract.Stat(projectRoot, projectcontract.Lock)
	if err != nil {
		return false, false, err
	}
	return !manifest.Exists, !lock.Exists, nil
}

func validateProjectManifestPack(pack ProjectManifestPack) error {
	if !idPattern.MatchString(pack.ID) || len(pack.SurfaceIntents) == 0 {
		return errors.New("project manifest Pack must use a valid ID and surface intents")
	}
	if len(pack.Surfaces) == 0 || digestJSON(pack.Surfaces) != digestJSON(sortedProjectSurfaces(pack.Surfaces)) {
		return errors.New("project manifest surfaces are empty, duplicated, or unsorted")
	}
	for _, surface := range pack.Surfaces {
		if err := ValidateSurface(surface); err != nil {
			return err
		}
	}
	selection, err := canonicalSelection(pack.Selection)
	if err != nil || digestJSON(selection) != digestJSON(pack.Selection) || pack.Selection.Roots == nil || pack.Aliases == nil {
		return errors.New("project manifest selection and aliases are incomplete or non-canonical")
	}
	aliases := cloneAliases(pack.Aliases)
	if err := canonicalizeAliases(&aliases); err != nil || digestJSON(aliases) != digestJSON(pack.Aliases) {
		return errors.New("project manifest aliases are invalid or non-canonical")
	}
	if len(pack.SurfaceIntents) != len(pack.Surfaces) {
		return errors.New("project manifest surface intents do not exactly cover installed surfaces")
	}
	for i, intent := range pack.SurfaceIntents {
		canonical, selectionErr := canonicalSelection(intent.Selection)
		intentAliases := cloneAliases(intent.Aliases)
		aliasErr := canonicalizeAliases(&intentAliases)
		if intent.Surface != pack.Surfaces[i] || !semverPattern.MatchString(intent.Version) || intent.Selection.Roots == nil || intent.Aliases == nil || selectionErr != nil || aliasErr != nil || digestJSON(canonical) != digestJSON(intent.Selection) || digestJSON(intentAliases) != digestJSON(intent.Aliases) {
			return errors.New("project manifest surface intents are incomplete or non-canonical")
		}
	}
	derived := deriveProjectManifestPack(ProjectManifestPack{ID: pack.ID, SurfaceIntents: pack.SurfaceIntents})
	if derived.Version != pack.Version || digestJSON(derived.Surfaces) != digestJSON(pack.Surfaces) || digestJSON(derived.Selection) != digestJSON(pack.Selection) || digestJSON(derived.Aliases) != digestJSON(pack.Aliases) {
		return errors.New("project manifest aggregate view does not match surface intents")
	}
	return nil
}

func validateProjectInstallation(manifest ProjectContractProposal, lock ProjectLockProposal) error {
	if len(manifest.Packs) == 0 {
		return errors.New("project manifest must contain at least one direct Pack")
	}
	manifestPacks := make(map[string]ProjectManifestPack, len(manifest.Packs))
	for i, candidate := range manifest.Packs {
		if candidate.ID == "" || manifestPacks[candidate.ID].ID != "" || i > 0 && manifest.Packs[i-1].ID >= candidate.ID {
			return errors.New("project manifest Packs must be unique and sorted by ID")
		}
		if err := validateProjectManifestPack(candidate); err != nil {
			return err
		}
		manifestPacks[candidate.ID] = candidate
	}
	if manifest.SchemaVersion != projectManifestSchemaVersion {
		return errors.New("project manifest schema version is unsupported")
	}
	if !supportedProjectLockVersion(lock) {
		return errors.New("project lock schema version is unsupported")
	}
	if lock.Path != "packy.lock.json" {
		return errors.New("project lock path is invalid")
	}
	receiptSelections := map[string]ResourceSelection{}
	receiptSurfaces := map[string]map[Surface]bool{}
	for _, receipt := range lock.Receipts {
		direct, found := manifestPacks[receipt.Pack.ID]
		if !found || !projectSupportsSurface(direct.Surfaces, receipt.Surface) {
			return errors.New("project receipt identity does not match direct manifest intent")
		}
		intents := projectSurfaceIntents(direct)
		matchedIntent := false
		for _, intent := range intents {
			if intent.Surface != receipt.Surface {
				continue
			}
			if intent.Version != receipt.Pack.Version {
				return errors.New("project receipt version does not match manifest surface intent")
			}
			receiptAliases := cloneAliases(receipt.Aliases)
			_ = canonicalizeAliases(&receiptAliases)
			if digestJSON(intent.Selection) != digestJSON(receipt.Selection) || digestJSON(intent.Aliases) != digestJSON(receiptAliases) {
				return errors.New("project receipt selection or aliases do not match manifest intent")
			}
			matchedIntent = true
			break
		}
		if !matchedIntent {
			return errors.New("project receipt surface has no direct manifest intent")
		}
		if receiptSurfaces[receipt.Pack.ID] == nil {
			receiptSurfaces[receipt.Pack.ID] = map[Surface]bool{}
			receiptSelections[receipt.Pack.ID] = cloneSelection(receipt.Selection)
		} else {
			receiptSelections[receipt.Pack.ID] = mergeProjectReceiptSelections(receiptSelections[receipt.Pack.ID], receipt.Selection)
		}
		receiptSurfaces[receipt.Pack.ID][receipt.Surface] = true
	}
	for _, direct := range manifest.Packs {
		if len(receiptSurfaces[direct.ID]) != len(direct.Surfaces) || digestJSON(receiptSelections[direct.ID]) != digestJSON(direct.Selection) {
			return errors.New("project receipts do not exactly cover direct manifest intent")
		}
	}
	if lock.ResourceGraph.Resources == nil || lock.Projections == nil {
		return errors.New("project lock omits required receipt evidence")
	}
	resources := make(map[ResourceIdentity]bool, len(lock.ResourceGraph.Resources))
	for _, fact := range lock.ResourceGraph.Resources {
		if fact.Resource.Kind == "" || fact.Resource.ID == "" || resources[fact.Resource] {
			return errors.New("project lock resource graph is malformed or contains duplicate identities")
		}
		resources[fact.Resource] = true
	}
	seenTargets := make(map[string]bool, len(lock.Projections))
	sharedTargets := make(map[string]ProjectProjectionPlan, len(lock.Projections))
	validPackIDs := map[string]bool{}
	validPackSurfaces := map[string]map[Surface]bool{}
	for _, direct := range manifest.Packs {
		validPackIDs[direct.ID] = true
		validPackSurfaces[direct.ID] = map[Surface]bool{}
		for _, surface := range direct.Surfaces {
			validPackSurfaces[direct.ID][surface] = true
		}
	}
	for _, projection := range lock.Projections {
		if projection.Mode != "copy_tree" && projection.Mode != "copy_file" && projection.Mode != "merge_marked_file" {
			return fmt.Errorf("project lock projection %s has unsupported mode %q", projection.Resource, projection.Mode)
		}
		physicalTargetKey := projection.Target
		targetKey := string(projection.Surface) + "\x00" + projection.Target
		if projection.Mode == "merge_marked_file" {
			physicalTargetKey = projection.Resource.String() + "\x00" + projection.Target
			targetKey = string(projection.Surface) + "\x00" + physicalTargetKey
		}
		if projection.Resource.Kind == "" || projection.Resource.ID == "" || !safeProjectContractTarget(projection.Target) || seenTargets[targetKey] || !validPackIDs[projection.OwnerPack] || !validPackSurfaces[projection.OwnerPack][projection.Surface] || projection.ObservedState != "installed" || !projectDigestPattern.MatchString(projection.DesiredFingerprint) {
			return errors.New("project lock contains malformed, duplicate, or unauthorized projection evidence")
		}
		if projection.Mode == "copy_tree" || projection.Mode == "copy_file" {
			if shared, found := sharedTargets[physicalTargetKey]; found && (shared.OwnerPack != projection.OwnerPack || shared.Resource != projection.Resource || shared.DesiredFingerprint != projection.DesiredFingerprint) {
				return errors.New("project lock contains incompatible shared projection evidence")
			}
			sharedTargets[physicalTargetKey] = projection
		}
		if (projection.Mode == "copy_tree" || projection.Mode == "copy_file") && !resources[projection.Resource] {
			return fmt.Errorf("project lock projection %s is outside the receipt resource closure", projection.Resource)
		}
		if projection.FileMode == 0 || projection.FileMode&^0o777 != 0 {
			return fmt.Errorf("project lock projection %s has unsupported file mode", projection.Resource)
		}
		seenTargets[targetKey] = true
	}
	return nil
}

func validProjectActivationCategory(category ProjectActivationCategory) bool {
	switch category {
	case ProjectActivationExternalRequirements, ProjectActivationTrust, ProjectActivationAuthentication:
		return true
	default:
		return false
	}
}

func safeProjectContractTarget(target string) bool {
	return target != "" && target != "." && !filepath.IsAbs(target) && !strings.Contains(target, "\\") && target != ".." && !strings.HasPrefix(target, "../") && filepath.ToSlash(filepath.Clean(filepath.FromSlash(target))) == target
}

func projectRepairCommand(packID string, surface Surface) string {
	return fmt.Sprintf("packy update %s --surface %s --project --force --yes", packID, surface)
}

// projectTargetRepair names the repair for a drifted projection target. A
// target that fails validateProjectTargetPath blocks the repair until the
// unsafe path is removed.
func projectTargetRepair(projectRoot, target, repair string) string {
	if validateProjectTargetPath(projectRoot, filepath.Join(projectRoot, filepath.FromSlash(target))) != nil {
		return unsafeProjectTargetRepair(repair)
	}
	return repair
}

func unsafeProjectTargetRepair(repair string) string {
	return "remove the unsafe link or non-directory project path, then run " + repair
}

func inspectOfflineProjectFiles(contract projectcontract.Store, projectRoot string, installation ProjectInstallation, repair string) (bool, []ProjectInstallBlocker, error) {
	healthy := true
	var blockers []ProjectInstallBlocker
	if manifest, err := contract.Stat(projectRoot, projectcontract.Manifest); err != nil || !manifest.Regular || manifest.Mode != 0o644 {
		healthy = false
		blockers = append(blockers, ProjectInstallBlocker{Code: "project_drift", Target: "packy.json", Detail: "the project manifest is missing, unsafe, or has the wrong mode", Remediation: "restore the project manifest before reconciliation"})
	}
	lockData, err := contract.Read(projectRoot, projectcontract.Lock)
	if err != nil {
		return false, nil, err
	}
	canonicalLock, err := marshalProjectLock(installation.Lock)
	if err != nil {
		return false, nil, err
	}
	if lock, statErr := contract.Stat(projectRoot, projectcontract.Lock); statErr != nil || !lock.Regular || lock.Mode != 0o644 {
		healthy = false
		blockers = append(blockers, ProjectInstallBlocker{Code: "project_drift", Target: "packy.lock.json", Detail: "the generated project lock type or mode has changed", Remediation: "restore packy.lock.json as a regular file with mode 0644"})
	} else if string(lockData) != string(canonicalLock) {
		healthy = false
		blockers = append(blockers, ProjectInstallBlocker{Code: "project_drift", Target: "packy.lock.json", Detail: "the generated project lock bytes have changed", Remediation: repair})
	}
	return healthy, blockers, nil
}

func inspectProjectNoticeFile(contract projectcontract.Store, projectRoot string, installation ProjectInstallation, packID string, surface Surface) (bool, []ProjectInstallBlocker, error) {
	file, err := contract.Stat(projectRoot, projectcontract.Notices)
	if err != nil {
		return false, nil, err
	} else if !file.Exists {
		return false, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notices are missing", Remediation: "restore the exact locked notice contribution"}}, nil
	} else if !file.Regular {
		return false, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notices target is unsafe", Remediation: "restore the exact locked notice contribution"}}, nil
	}
	noticesData, err := contract.Read(projectRoot, projectcontract.Notices)
	if err != nil {
		return false, nil, err
	}
	start, end := projectcontract.NoticeMarkers(packID, string(surface))
	notices := string(noticesData)
	fragment, found := projectcontract.ExtractNotice(notices, start, end)
	locked, receiptFound := projectNoticeReceiptProjection(installation.Lock.Receipts, packID, surface)
	if !found || strings.Count(notices, start) != 1 || strings.Count(notices, end) != 1 || !receiptFound || fingerprintProjectBytes([]byte(fragment)) != locked.Digest || uint32(file.Mode) != locked.FileMode {
		return false, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution or mode differs from the lock", Remediation: "restore the exact locked notice contribution"}}, nil
	}
	return true, nil, nil
}

func (r JSONProjectStatusReport) MarshalJSON() ([]byte, error) {
	type report JSONProjectStatusReport
	packs := r.Packs
	if packs == nil {
		packs = []JSONProjectPackStatus{}
	}
	return json.Marshal(report{
		SchemaVersion: r.SchemaVersion, Report: r.Report, ProjectRoot: r.ProjectRoot,
		Packs: packs, Error: r.Error,
	})
}
