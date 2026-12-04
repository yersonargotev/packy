package lifecycle

import (
	"context"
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
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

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
	Category      receipt.ProjectActivationCategory `json:"category"`
	Resource      pack.ResourceIdentity             `json:"resource"`
	Detail        string                            `json:"detail"`
	Coverage      ProjectRuntimeCoverage            `json:"coverage"`
	GlobalVersion string                            `json:"global_version,omitempty"`
	Conflict      string                            `json:"conflict,omitempty"`
}

type ProjectProjectionStatus struct {
	Resource            pack.ResourceIdentity `json:"resource"`
	Target              string                `json:"target"`
	Mode                string                `json:"mode"`
	Health              string                `json:"health"`
	ObservedFingerprint string                `json:"observed_fingerprint"`
	DesiredFingerprint  string                `json:"desired_fingerprint"`
	OwnerPack           string                `json:"owner_pack"`
	Surface             pack.Surface          `json:"surface"`
}

// ProjectPackStatus is the shared project installation and personal runtime
// of one Pack surface of a project.
type ProjectPackStatus struct {
	Pack                           ProjectManifestPack
	Surface                        pack.Surface
	Installation                   ProjectInstallationState
	Runtime                        ProjectRuntimeState
	RuntimeRequired                bool
	RuntimeEffects                 []ProjectRuntimeEffectStatus
	Readiness                      readiness.ReadinessStatus
	Conditions                     []readiness.ReadinessCondition
	Projections                    []ProjectProjectionStatus
	Blockers                       []ProjectInstallBlocker
	PendingHumanActions            []string
	Evidence                       []string
	ControlledCheck                readiness.ControlledCheckStatus
	ControlledCheckActionAvailable bool
	Requirement                    string
	RequirementSatisfied           bool
	readinessObservation           readiness.ReadinessObservation
	readinessRevision              string
	controlledCheckObservation     SurfaceInspection
}

// ProjectStatusReport is the status of the Pack surfaces of one project.
type ProjectStatusReport struct {
	// ProjectRoot is the disclosed project root, never a host path.
	ProjectRoot string
	Packs       []ProjectPackStatus

	contractAbsent bool
}

// ContractAbsentFinding returns the project verification finding for a report
// that has no Pack to show because the project has no Pack contract.
func (r ProjectStatusReport) ContractAbsentFinding() (ProjectVerificationFinding, bool) {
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
	Surface          pack.Surface
	RequireInstalled bool
	RequireUsable    bool
	PackyHome        string
	Adapters         map[pack.Surface]SurfaceAdapter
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

func ProjectHasReceipt(contract projectcontract.Store, projectRoot, packID string, surface pack.Surface) (bool, error) {
	lock, found, err := readExistingProjectLock(contract, projectRoot)
	if err != nil || !found {
		return false, err
	}
	return hasProjectReceipt(lock, packID, surface), nil
}

func hasProjectReceipt(lock ProjectLockProposal, packID string, surface pack.Surface) bool {
	return slices.ContainsFunc(lock.Receipts, func(receipt receipt.InstalledPackReceipt) bool {
		return receipt.Pack.ID == packID && receipt.Surface == surface
	})
}

func projectLockForPack(lock ProjectLockProposal, packID string) ProjectLockProposal {
	resources := map[pack.ResourceIdentity]bool{}
	receipts := make([]receipt.InstalledPackReceipt, 0)
	for _, receipt := range lock.Receipts {
		if receipt.Pack.ID == packID {
			receipts = append(receipts, receipt)
			for _, resource := range receipt.Resources {
				resources[resource] = true
			}
		}
	}
	lock.Receipts = receipts
	facts := make([]pack.ResourceClosureFact, 0, len(resources))
	for resource := range resources {
		facts = append(facts, pack.ResourceClosureFact{Resource: resource, Role: pack.ResourceRoleRoot, DependencyChain: []pack.ResourceIdentity{resource}, Requires: []pack.ResourceIdentity{}, Notices: []pack.ResourceIdentity{}})
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].Resource.String() < facts[j].Resource.String() })
	lock.ResourceGraph = pack.ResourceGraph{Resources: facts}
	filterResource := func(identity pack.ResourceIdentity) bool { return resources[identity] }
	bindings := make([]receipt.LifecycleBinding, 0, len(lock.Bindings))
	for _, binding := range lock.Bindings {
		if filterResource(pack.ResourceIdentity{Kind: binding.Kind, ID: binding.ID}) {
			bindings = append(bindings, binding)
		}
	}
	lock.Bindings = bindings
	degradations := make([]LifecycleExclusion, 0, len(lock.Degradations))
	for _, degradation := range lock.Degradations {
		identity, err := pack.ParseResourceIdentity(degradation.ID)
		if degradation.ResourceKind == "" || err == nil && filterResource(identity) {
			degradations = append(degradations, degradation)
		}
	}
	lock.Degradations = degradations
	sensitive := make([]receipt.ProjectSensitiveDisclosure, 0, len(lock.Sensitive))
	for _, disclosure := range lock.Sensitive {
		if filterResource(disclosure.Resource) || disclosure.Resource == (pack.ResourceIdentity{Kind: "pack", ID: packID}) {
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

func projectReceiptResources(lock ProjectLockProposal, packID string, surface pack.Surface) []pack.ResourceIdentity {
	resources := map[pack.ResourceIdentity]bool{}
	for _, receipt := range lock.Receipts {
		if receipt.Pack.ID != packID || receipt.Surface != surface {
			continue
		}
		for _, resource := range receipt.Resources {
			resources[resource] = true
		}
	}
	result := make([]pack.ResourceIdentity, 0, len(resources))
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
	if err := pack.StrictDecode(manifestData, &document); err != nil {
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

func InspectProjectStatus(ctx context.Context, request ProjectStatusRequest) (ProjectStatusReport, error) {
	report := ProjectStatusReport{ProjectRoot: "<project-root>", Packs: []ProjectPackStatus{}}
	if request.Surface != "" {
		if err := pack.ValidateSurface(request.Surface); err != nil {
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
			var catalogRef pack.CatalogRef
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
					for _, disclosure := range document.DisclosureApprovals {
						for _, detail := range disclosure.Details {
							effects = append(effects, ProjectRuntimeEffectStatus{Category: disclosure.Category, Resource: detail.Resource, Detail: detail.Detail, Coverage: ProjectRuntimeCoverageProject})
						}
					}
					pendingActions = append(pendingActions, fmt.Sprintf("packy deactivate %s --surface %s --project", request.PackID, request.Surface))
				}
			}
			readiness, conditions := readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
				Pack:    pack.Pack{ID: request.PackID, Version: version, ReadinessObligations: []pack.ReadinessObligation{}},
				Surface: request.Surface, Scope: readiness.ReadinessScopeProject, Revision: "project-installation-absent", ObservedAt: request.ObservedAt,
			})
			report.Packs = append(report.Packs, ProjectPackStatus{
				Pack:    ProjectManifestPack{ID: request.PackID, Version: version, CatalogRef: catalogRef, Surfaces: []pack.Surface{request.Surface}, Selection: pack.ResourceSelection{Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}},
				Surface: request.Surface, Installation: ProjectInstallationAbsent, Runtime: runtime, RuntimeRequired: len(effects) > 0,
				RuntimeEffects: effects, Readiness: readiness, Conditions: conditions, Projections: []ProjectProjectionStatus{}, Blockers: blockers, PendingHumanActions: pack.SortedUnique(pendingActions), Evidence: []string{}, Requirement: requirement, RequirementSatisfied: requirementSatisfied,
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
	for _, p := range installation.Manifest.Packs {
		packLock := projectLockForPack(installation.Lock, p.ID)
		for _, surface := range p.Surfaces {
			surfacePack := p
			for _, intent := range projectSurfaceIntents(p) {
				if intent.Surface == surface {
					surfacePack.Version = intent.Version
					break
				}
			}
			if request.PackID != "" && request.PackID != p.ID {
				continue
			}
			if request.Surface != "" && request.Surface != surface {
				continue
			}
			adapter := request.Adapters[surface]
			if adapter == nil {
				return report, fmt.Errorf("project installation inspection does not support CLI surface %q", surface)
			}
			repair := projectRepairCommand(p.ID, surface)
			contractHealthy, contractBlockers, inspectErr := inspectOfflineProjectFiles(request.Contract, request.ProjectRoot, installation, repair)
			if inspectErr != nil {
				return report, inspectErr
			}
			scopedInstallation := projectInstallationForPack(installation, p.ID)
			readinessPack := projectReadinessPack(packLock, surface, surfacePack)
			resolutions, unobservedRequirements := observeProjectRequirements(ctx, readinessPack.Requires.Tools, request.Resolver)
			observation, inspectErr := inspectSurface(ctx, adapter, SurfaceTransition{
				ProjectRoot: request.ProjectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionPresent, ProjectInspectionScope: request.InspectionScope, ResolvedExecutables: resolutions, ObservedAt: request.ObservedAt,
			})
			if inspectErr != nil {
				return report, inspectErr
			}
			projections, inspectErr := projectProjectionStatusesFromObservation(request.ProjectRoot, installation.Lock, observation, surface, p.ID, request.InspectionScope)
			if inspectErr != nil {
				return report, inspectErr
			}
			blockers := append([]ProjectInstallBlocker{}, contractBlockers...)
			blockers = append(blockers, projectCompositionBlockers(readiness.SkillDiscoveryBlockers(observation.SkillDiscovery))...)
			for _, resolution := range resolutions {
				if !resolution.Available {
					blockers = append(blockers, ProjectInstallBlocker{Code: "external_requirement_missing", Detail: "required executable " + resolution.Tool + " is missing", Remediation: "install the required executable and rerun project status"})
				}
			}
			noticeHealthy, noticeBlockers, inspectErr := inspectProjectNoticeFile(request.Contract, request.ProjectRoot, installation, p.ID, surface)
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
			controlledCheck := readiness.ControlledCheckStatus{State: readiness.ControlledCheckUnknown}
			if request.PackyHome != "" && state == ProjectInstallationInstalled {
				projectDigest, digestErr := projectActivationRootDigest(request.ProjectRoot)
				if digestErr != nil {
					return report, digestErr
				}
				identity := controlledCheckIdentityFor(readinessPack, surface, ControlledCheckProject, projectDigest, projectReceiptResources(installation.Lock, p.ID, surface), observation, normalizedControlledCheckDescriptor(surface, observation.ControlledCheck))
				controlledCheck, inspectErr = NewFileControlledCheckStore(request.PackyHome).Status(ctx, identity)
				if inspectErr != nil {
					return report, inspectErr
				}
			}
			readinessStatus, conditions := readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
				Pack: readinessPack, Surface: surface, Scope: readiness.ReadinessScopeProject,
				Projections: projectReadinessProjections(projections, state), Resolutions: resolutions, UnobservedRequirements: unobservedRequirements, Observation: observation.Readiness, Revision: observation.Revision, ObservedAt: request.ObservedAt,
				ControlledCheck: &controlledCheck,
			})
			runtime := ProjectRuntimeNotRequired
			effects := pendingProjectRuntimeEffects(categories)
			if runtimeRequired {
				runtime, effects = projectPersonalRuntimeStatus(ctx, adapter, request.PackyHome, request.ProjectRoot, surfacePack, surface, state, packLock, categories)
			}
			status := ProjectPackStatus{Pack: surfacePack, Surface: surface, Installation: state, Runtime: runtime, RuntimeRequired: runtimeRequired, RuntimeEffects: effects, Readiness: readinessStatus, Conditions: conditions, Projections: projections, Blockers: blockers, PendingHumanActions: append([]string{}, observation.Readiness.PendingHumanActions...), Evidence: append([]string{}, observation.Readiness.Evidence...), ControlledCheck: controlledCheck, ControlledCheckActionAvailable: readiness.ControlledCheckActionAvailable(readinessStatus, conditions), RequirementSatisfied: true, readinessObservation: observation.Readiness, readinessRevision: observation.Revision, controlledCheckObservation: SurfaceInspection{Projections: observation.Projections, SkillDiscovery: observation.SkillDiscovery, ControlledCheck: observation.ControlledCheck}}
			switch runtime {
			case ProjectRuntimePending, ProjectRuntimeStale:
				if runtimeRequired {
					status.PendingHumanActions = append(status.PendingHumanActions, fmt.Sprintf("packy activate %s --surface %s --project", p.ID, surface))
				}
			case ProjectRuntimeBlocked:
				status.PendingHumanActions = append(status.PendingHumanActions, fmt.Sprintf("packy deactivate %s --surface %s --project", p.ID, surface))
			}
			for _, action := range []string{unsafeProjectTargetRepair(repair), repair} {
				if slices.ContainsFunc(blockers, func(blocker ProjectInstallBlocker) bool { return blocker.Remediation == action }) {
					status.PendingHumanActions = append(status.PendingHumanActions, action)
					break
				}
			}
			status.PendingHumanActions = pack.SortedUnique(status.PendingHumanActions)
			if request.RequireInstalled {
				status.Requirement = "installed"
				status.RequirementSatisfied = state == ProjectInstallationInstalled
			}
			if request.RequireUsable {
				status.Requirement = "usable"
				status.RequirementSatisfied = state == ProjectInstallationInstalled && readinessStatus.SatisfiesUsable() && (!runtimeRequired || runtime == ProjectRuntimeActive)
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

func projectReadinessPack(lock ProjectLockProposal, surface pack.Surface, installed ProjectManifestPack) pack.Pack {
	for _, receipt := range lock.Receipts {
		if receipt.Surface == surface {
			return pack.Pack{ID: installed.ID, Version: installed.Version, ReadinessObligations: append([]pack.ReadinessObligation(nil), receipt.ReadinessObligations...), Requires: pack.Requirements{Tools: append([]string(nil), receipt.ExternalRequirements...)}}
		}
	}
	return pack.Pack{ID: installed.ID, Version: installed.Version, ReadinessObligations: []pack.ReadinessObligation{}, Requires: pack.Requirements{Tools: []string{}}}
}

func observeProjectRequirements(ctx context.Context, requirements []string, resolver ExecutableResolver) ([]readiness.ExecutableResolution, []string) {
	resolutions := make([]readiness.ExecutableResolution, 0, len(requirements))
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

func inspectOrphanedProjectActivations(ctx context.Context, request ProjectStatusRequest, excluded map[string]bool) ([]ProjectPackStatus, error) {
	directory, err := projectActivationDirectory(request.PackyHome, request.ProjectRoot)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return []ProjectPackStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	statuses := make([]ProjectPackStatus, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "state-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(directory, entry.Name()))
		if readErr != nil {
			return nil, readErr
		}
		var candidate projectActivationDocument
		if pack.StrictDecode(data, &candidate) != nil {
			continue
		}
		surface := candidate.State.Surface
		if err := pack.ValidateSurface(surface); err != nil {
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

func inspectOrphanedProjectActivationDocument(ctx context.Context, request ProjectStatusRequest, document projectActivationDocument) (ProjectPackStatus, error) {
	runtime := ProjectRuntimeOrphaned
	effects := []ProjectRuntimeEffectStatus{}
	for _, disclosure := range document.DisclosureApprovals {
		for _, detail := range disclosure.Details {
			effects = append(effects, ProjectRuntimeEffectStatus{Category: disclosure.Category, Resource: detail.Resource, Detail: detail.Detail, Coverage: ProjectRuntimeCoverageProject})
		}
	}
	blockers := []ProjectInstallBlocker{}
	readiness, conditions := readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
		Pack: pack.Pack{ID: document.State.PackID, Version: document.State.Version, ReadinessObligations: []pack.ReadinessObligation{}}, Surface: document.State.Surface,
		Scope: readiness.ReadinessScopeProject, Revision: "project-installation-absent", ObservedAt: request.ObservedAt,
	})
	return ProjectPackStatus{
		Pack:    ProjectManifestPack{ID: document.State.PackID, Version: document.State.Version, CatalogRef: document.State.CatalogRef, Surfaces: []pack.Surface{document.State.Surface}, Selection: pack.ResourceSelection{Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}},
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

func ProjectStatus(ctx context.Context, deps Deps, request ProjectStatusRequest) (ProjectStatusReport, error) {
	f := newEngine(deps)
	request.ObservedAt, request.Contract = f.observationTime(), f.Contract
	report, err := InspectProjectStatus(ctx, request)
	if err != nil {
		return report, err
	}
	installation, installationErr := LoadProjectInstallation(f.Contract, request.ProjectRoot)
	catalogAvailable := make(map[string]bool, len(report.Packs))
	for i := range report.Packs {
		status := &report.Packs[i]
		var p pack.Pack
		ref := status.Pack.CatalogRef
		if status.Pack.Version != "" {
			if installationErr == nil {
				if installed := projectReceiptCatalogRef(installation.Lock, status.Pack.ID, status.Surface); installed != (pack.CatalogRef{}) {
					ref = installed
					status.Pack.CatalogRef = installed
				}
			}
			if !f.catalogRegistered(ref.Repository) {
				return report, pack.NewUnregisteredCatalogError(status.Pack.ID, ref.Repository)
			}
			p, err = f.Catalog.ResolveIntentPackAt(ctx, status.Pack.ID, status.Pack.Version, ref)
		} else {
			p, err = f.Catalog.Show(ctx, status.Pack.ID)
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
			identity := controlledCheckIdentityFor(p, status.Surface, ControlledCheckProject, digest, projectReceiptResources(installation.Lock, status.Pack.ID, status.Surface), status.controlledCheckObservation, normalizedControlledCheckDescriptor(status.Surface, status.controlledCheckObservation.ControlledCheck))
			status.ControlledCheck, err = store.Status(ctx, identity)
			if err != nil {
				return report, err
			}
		} else {
			status.ControlledCheck = readiness.ControlledCheckStatus{State: readiness.ControlledCheckUnknown}
		}
		resolutions, resolveErr := f.resolveExecutables(ctx, p, status.Surface, false)
		unobservedRequirements := []string{}
		if resolveErr != nil {
			status.Blockers = append(status.Blockers, ProjectInstallBlocker{
				Code: "external_requirement_unobservable", Detail: resolveErr.Error(),
				Remediation: "configure executable inspection and rerun project status",
			})
			unobservedRequirements = append(unobservedRequirements, p.Requires.Tools...)
			resolutions = nil
		}
		status.Readiness, status.Conditions = readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
			Pack: p, Surface: status.Surface, Scope: readiness.ReadinessScopeProject,
			Projections: projectReadinessProjections(status.Projections, status.Installation), Resolutions: resolutions, UnobservedRequirements: unobservedRequirements,
			Observation: status.readinessObservation, Revision: status.readinessRevision, ObservedAt: request.ObservedAt, ControlledCheck: &status.ControlledCheck,
		})
		status.ControlledCheckActionAvailable = readiness.ControlledCheckActionAvailable(status.Readiness, status.Conditions)
		if request.RequireUsable {
			status.RequirementSatisfied = status.Installation == ProjectInstallationInstalled && status.Readiness.SatisfiesUsable() && (!status.RuntimeRequired || status.Runtime == ProjectRuntimeActive || status.Runtime == ProjectRuntimeInheritedGlobal)
		}
	}
	if f.Receipts == nil {
		return report, nil
	}
	hasInstalledRuntime := false
	for _, status := range report.Packs {
		hasInstalledRuntime = hasInstalledRuntime || status.Installation != ProjectInstallationAbsent && status.RuntimeRequired
	}
	if !hasInstalledRuntime {
		return report, nil
	}
	installation, err = LoadProjectInstallation(f.Contract, request.ProjectRoot)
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
		status.PendingHumanActions = pack.SortedUnique(pendingActions)
		if request.RequireUsable {
			status.RequirementSatisfied = status.Installation == ProjectInstallationInstalled && status.Readiness.SatisfiesUsable() && (status.Runtime == ProjectRuntimeActive || status.Runtime == ProjectRuntimeInheritedGlobal)
		}
	}
	return report, nil
}

func projectReadinessProjections(values []ProjectProjectionStatus, installation ProjectInstallationState) []readiness.ProjectionStatus {
	result := make([]readiness.ProjectionStatus, 0, len(values)+1)
	for _, value := range values {
		result = append(result, readiness.ProjectionStatus{
			ID: value.Resource.String(), Target: value.Target, Health: readiness.ProjectionHealth(value.Health),
			ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint,
		})
	}
	if installation != ProjectInstallationInstalled {
		health := readiness.ProjectionDrifted
		if installation == ProjectInstallationAbsent {
			health = readiness.ProjectionMissing
		}
		result = append(result, readiness.ProjectionStatus{ID: "project-installation", Health: health})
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

func projectProjectionStatusesFromObservation(projectRoot string, lock ProjectLockProposal, observation SurfaceInspection, surface pack.Surface, packID string, inspectionScope ProjectInspectionScope) ([]ProjectProjectionStatus, error) {
	observed := make(map[pack.ResourceIdentity]ObservedProjection, len(observation.Projections))
	for _, projection := range observation.Projections {
		resource, err := pack.ParseResourceIdentity(projection.ID)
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

func projectPersonalRuntimeStatus(ctx context.Context, adapter SurfaceAdapter, packyHome, projectRoot string, pack ProjectManifestPack, surface pack.Surface, installation ProjectInstallationState, lock ProjectLockProposal, categories []ProjectActivationCategoryPreview) (ProjectRuntimeState, []ProjectRuntimeEffectStatus) {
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
	for _, disclosure := range document.DisclosureApprovals {
		for _, detail := range disclosure.Details {
			approved[projectRuntimeDisclosureKey(disclosure.Category, detail.Resource, detail.Detail)] = true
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

func validateProjectManifestPack(p ProjectManifestPack) error {
	if !pack.IdPattern.MatchString(p.ID) || len(p.SurfaceIntents) == 0 {
		return errors.New("project manifest Pack must use a valid ID and surface intents")
	}
	if len(p.Surfaces) == 0 || digestJSON(p.Surfaces) != digestJSON(sortedProjectSurfaces(p.Surfaces)) {
		return errors.New("project manifest surfaces are empty, duplicated, or unsorted")
	}
	for _, surface := range p.Surfaces {
		if err := pack.ValidateSurface(surface); err != nil {
			return err
		}
	}
	selection, err := pack.CanonicalSelection(p.Selection)
	if err != nil || digestJSON(selection) != digestJSON(p.Selection) || p.Selection.Roots == nil || p.Aliases == nil {
		return errors.New("project manifest selection and aliases are incomplete or non-canonical")
	}
	aliases := receipt.CloneAliases(p.Aliases)
	if err := receipt.CanonicalizeAliases(&aliases); err != nil || digestJSON(aliases) != digestJSON(p.Aliases) {
		return errors.New("project manifest aliases are invalid or non-canonical")
	}
	if len(p.SurfaceIntents) != len(p.Surfaces) {
		return errors.New("project manifest surface intents do not exactly cover installed surfaces")
	}
	for i, intent := range p.SurfaceIntents {
		canonical, selectionErr := pack.CanonicalSelection(intent.Selection)
		intentAliases := receipt.CloneAliases(intent.Aliases)
		aliasErr := receipt.CanonicalizeAliases(&intentAliases)
		if intent.Surface != p.Surfaces[i] || !pack.SemverPattern.MatchString(intent.Version) || intent.Selection.Roots == nil || intent.Aliases == nil || selectionErr != nil || aliasErr != nil || digestJSON(canonical) != digestJSON(intent.Selection) || digestJSON(intentAliases) != digestJSON(intent.Aliases) {
			return errors.New("project manifest surface intents are incomplete or non-canonical")
		}
	}
	derived := deriveProjectManifestPack(ProjectManifestPack{ID: p.ID, SurfaceIntents: p.SurfaceIntents})
	if derived.Version != p.Version || digestJSON(derived.Surfaces) != digestJSON(p.Surfaces) || digestJSON(derived.Selection) != digestJSON(p.Selection) || digestJSON(derived.Aliases) != digestJSON(p.Aliases) {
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
	receiptSelections := map[string]pack.ResourceSelection{}
	receiptSurfaces := map[string]map[pack.Surface]bool{}
	for _, installed := range lock.Receipts {
		direct, found := manifestPacks[installed.Pack.ID]
		if !found || !projectSupportsSurface(direct.Surfaces, installed.Surface) {
			return errors.New("project receipt identity does not match direct manifest intent")
		}
		intents := projectSurfaceIntents(direct)
		matchedIntent := false
		for _, intent := range intents {
			if intent.Surface != installed.Surface {
				continue
			}
			if intent.Version != installed.Pack.Version {
				return errors.New("project receipt version does not match manifest surface intent")
			}
			receiptAliases := receipt.CloneAliases(installed.Aliases)
			_ = receipt.CanonicalizeAliases(&receiptAliases)
			if digestJSON(intent.Selection) != digestJSON(installed.Selection) || digestJSON(intent.Aliases) != digestJSON(receiptAliases) {
				return errors.New("project receipt selection or aliases do not match manifest intent")
			}
			matchedIntent = true
			break
		}
		if !matchedIntent {
			return errors.New("project receipt surface has no direct manifest intent")
		}
		if receiptSurfaces[installed.Pack.ID] == nil {
			receiptSurfaces[installed.Pack.ID] = map[pack.Surface]bool{}
			receiptSelections[installed.Pack.ID] = pack.CloneSelection(installed.Selection)
		} else {
			receiptSelections[installed.Pack.ID] = mergeProjectReceiptSelections(receiptSelections[installed.Pack.ID], installed.Selection)
		}
		receiptSurfaces[installed.Pack.ID][installed.Surface] = true
	}
	for _, direct := range manifest.Packs {
		if len(receiptSurfaces[direct.ID]) != len(direct.Surfaces) || digestJSON(receiptSelections[direct.ID]) != digestJSON(direct.Selection) {
			return errors.New("project receipts do not exactly cover direct manifest intent")
		}
	}
	if lock.ResourceGraph.Resources == nil || lock.Projections == nil {
		return errors.New("project lock omits required receipt evidence")
	}
	resources := make(map[pack.ResourceIdentity]bool, len(lock.ResourceGraph.Resources))
	for _, fact := range lock.ResourceGraph.Resources {
		if fact.Resource.Kind == "" || fact.Resource.ID == "" || resources[fact.Resource] {
			return errors.New("project lock resource graph is malformed or contains duplicate identities")
		}
		resources[fact.Resource] = true
	}
	seenTargets := make(map[string]bool, len(lock.Projections))
	sharedTargets := make(map[string]ProjectProjectionPlan, len(lock.Projections))
	validPackIDs := map[string]bool{}
	validPackSurfaces := map[string]map[pack.Surface]bool{}
	for _, direct := range manifest.Packs {
		validPackIDs[direct.ID] = true
		validPackSurfaces[direct.ID] = map[pack.Surface]bool{}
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

func validProjectActivationCategory(category receipt.ProjectActivationCategory) bool {
	switch category {
	case receipt.ProjectActivationExternalRequirements, receipt.ProjectActivationTrust, receipt.ProjectActivationAuthentication:
		return true
	default:
		return false
	}
}

func safeProjectContractTarget(target string) bool {
	return target != "" && target != "." && !filepath.IsAbs(target) && !strings.Contains(target, "\\") && target != ".." && !strings.HasPrefix(target, "../") && filepath.ToSlash(filepath.Clean(filepath.FromSlash(target))) == target
}

func projectRepairCommand(packID string, surface pack.Surface) string {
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

func inspectProjectNoticeFile(contract projectcontract.Store, projectRoot string, installation ProjectInstallation, packID string, surface pack.Surface) (bool, []ProjectInstallBlocker, error) {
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
