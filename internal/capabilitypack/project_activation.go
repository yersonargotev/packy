package capabilitypack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// ProjectActivationCategory separates consent for each class of sensitive
// project runtime behavior. Its values are portable lock identities.
type ProjectActivationCategory string

const (
	ProjectActivationExternalRequirements ProjectActivationCategory = "external-requirements"
	ProjectActivationTrust                ProjectActivationCategory = "trust"
	ProjectActivationAuthentication       ProjectActivationCategory = "authentication"
)

type ProjectActivationDisposition string

const (
	ProjectActivationPreviewable     ProjectActivationDisposition = "previewable"
	ProjectActivationNotRequired     ProjectActivationDisposition = "not-required"
	ProjectActivationConverged       ProjectActivationDisposition = "converged"
	ProjectActivationInheritedGlobal ProjectActivationDisposition = "inherited-global"
	ProjectActivationBlocked         ProjectActivationDisposition = "blocked"
)

// ProjectSensitiveDisclosure is carried in the portable lock. Detail is a
// declared identity, never an observed credential, command argument, or host
// path.
type ProjectSensitiveDisclosure struct {
	Category ProjectActivationCategory `json:"category"`
	Surface  Surface                   `json:"surface"`
	Resource ResourceIdentity          `json:"resource"`
	Detail   string                    `json:"detail"`
}

type ProjectActivationCategoryPreview struct {
	Kind             ProjectActivationCategory    `json:"kind"`
	Details          []ProjectSensitiveDisclosure `json:"details"`
	ApprovalRequired bool                         `json:"approval_required"`
}

type ProjectActivationRequest struct {
	PackID      string
	Surface     Surface
	ProjectRoot string
	PackyHome   string
	Adapter     SurfaceAdapter
}

// ProjectActivationPlan is the plan of one personal project activation.
// Digest seals it, except for the project root and the expected readiness.
type ProjectActivationPlan struct {
	// ProjectRoot is the disclosed project root, never a host path.
	ProjectRoot           string
	Pack                  ProjectManifestPack
	Surface               Surface
	RuntimeRequired       bool
	Disposition           ProjectActivationDisposition
	Categories            []ProjectActivationCategoryPreview
	SensitiveLockIdentity string
	RuntimeEffects        []ProjectRuntimeEffectStatus
	Digest                string
	ExpectedReadiness     ReadinessStatus
	Conditions            []ReadinessCondition
	projectRoot           string
	packyHome             string
}

type ProjectActivationApproval struct {
	Category ProjectActivationCategory `json:"category"`
	Digest   string                    `json:"digest"`
}

type ProjectActivationApplyRequest struct {
	Plan      ProjectActivationPlan
	Approvals []ProjectActivationApproval
	Adapter   SurfaceAdapter
}

// ProjectActivationResult is the verified outcome of an activation Apply.
type ProjectActivationResult struct {
	Digest     string
	Readiness  ReadinessStatus
	Conditions []ReadinessCondition
}

const projectActivationDocumentSchemaVersion = 2

type projectActivationState struct {
	SchemaVersion int    `json:"schema_version"`
	PackID        string `json:"pack_id"`
	Version       string `json:"version"`
	CatalogRef
	Surface               Surface `json:"surface"`
	ProjectRootDigest     string  `json:"project_root_digest"`
	SensitiveLockIdentity string  `json:"sensitive_lock_identity"`
	Active                bool    `json:"active"`
}

type projectActivationReceipt struct {
	Category ProjectActivationCategory    `json:"category"`
	Digest   string                       `json:"digest"`
	Details  []ProjectSensitiveDisclosure `json:"details"`
}

type projectActivationDocument struct {
	SchemaVersion         int                         `json:"schema_version"`
	State                 projectActivationState      `json:"state"`
	Approvals             []ProjectActivationApproval `json:"approvals"`
	Receipts              []projectActivationReceipt  `json:"receipts"`
	SensitiveLockIdentity string                      `json:"sensitive_lock_identity"`
}

func (f Facade) PreviewProjectActivation(ctx context.Context, request ProjectActivationRequest) (ProjectActivationPlan, error) {
	report := ProjectActivationPlan{ProjectRoot: "<project-root>", Categories: []ProjectActivationCategoryPreview{}, RuntimeEffects: []ProjectRuntimeEffectStatus{}, projectRoot: request.ProjectRoot, packyHome: request.PackyHome}
	if err := ValidateSurface(request.Surface); err != nil {
		return report, err
	}
	if request.ProjectRoot == "" || request.PackyHome == "" || request.PackID == "" || request.Adapter == nil {
		return report, errors.New("project activation preview requires the project root, Packy Home, pack, and surface adapter")
	}
	manifestMissing, lockMissing, err := projectContractMissing(f.contract, request.ProjectRoot)
	if err != nil {
		return report, err
	}
	if manifestMissing || lockMissing {
		return report, failurecode.Error{Code: failurecode.NotInstalled, Message: "project activation requires a valid project installation"}
	}
	installation, err := LoadProjectInstallation(f.contract, request.ProjectRoot)
	if err != nil {
		return report, err
	}
	pack, installed := findProjectManifestPack(installation.Manifest.Packs, request.PackID)
	if !installed || !projectSupportsSurface(pack.Surfaces, request.Surface) {
		return report, failurecode.Error{Code: failurecode.NotInstalled, Message: fmt.Sprintf("capability pack %q is not installed for CLI surface %q", request.PackID, request.Surface)}
	}
	orphanBlockers, err := projectOrphanedActivationBlockers(request.PackyHome, request.ProjectRoot, pack.ID, installation, true)
	if err != nil {
		return report, err
	}
	if len(orphanBlockers) > 0 {
		return report, errors.New(orphanBlockers[0].Detail + "; " + orphanBlockers[0].Remediation)
	}
	pack.CatalogRef = projectReceiptCatalogRef(installation.Lock, pack.ID, request.Surface)
	var resolver ExecutableResolver
	if f.activation != nil {
		resolver = f.activation.resolver
	}
	status, err := f.InspectProjectStatus(ctx, ProjectStatusRequest{ProjectRoot: request.ProjectRoot, PackID: request.PackID, Surface: request.Surface, PackyHome: request.PackyHome, RequireInstalled: true, Adapters: map[Surface]SurfaceAdapter{request.Surface: request.Adapter}, Resolver: resolver})
	if err != nil {
		return report, err
	}
	if len(status.Packs) != 1 || !status.Packs[0].RequirementSatisfied {
		return report, errors.New("project activation requires a healthy installed project projection")
	}
	document, exists, err := loadProjectActivationDocumentForSurface(request.PackyHome, request.ProjectRoot, request.PackID, request.Surface)
	if err != nil {
		return report, err
	}
	scopedInstallation := projectInstallationForPack(installation, pack.ID)
	observation, err := inspectSurface(ctx, request.Adapter, SurfaceTransition{ObservedAt: f.observationTime(), ProjectRoot: request.ProjectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionPresent})
	if err != nil {
		return report, err
	}
	if blockers := skillDiscoveryBlockers(observation.SkillDiscovery); len(blockers) > 0 {
		return report, errors.New(blockers[0].detailWithRemediation())
	}
	categories := projectActivationCategories(scopedInstallation.Lock, request.Surface)
	report.Pack, report.Surface, report.RuntimeEffects = pack, request.Surface, status.Packs[0].RuntimeEffects
	report.ExpectedReadiness, report.Conditions = status.Packs[0].Readiness, cloneReadinessConditions(status.Packs[0].Conditions)
	if status.Packs[0].Runtime == ProjectRuntimeBlocked {
		report.Categories, report.RuntimeRequired, report.Disposition = categories, len(categories) != 0, ProjectActivationBlocked
		report.SensitiveLockIdentity = projectSensitiveLockIdentity(scopedInstallation.Lock, categories)
		report.Digest = sealProjectActivationPlan(report)
		return report, nil
	}
	report.Categories = projectRuntimePendingCategories(categories, report.RuntimeEffects)
	report.RuntimeRequired = len(categories) != 0
	report.SensitiveLockIdentity = projectSensitiveLockIdentity(scopedInstallation.Lock, categories)
	if !report.RuntimeRequired {
		report.Disposition, report.Digest = ProjectActivationNotRequired, sealProjectActivationPlan(report)
		return report, nil
	}
	if status.Packs[0].Runtime == ProjectRuntimeInheritedGlobal {
		report.Disposition, report.Digest = ProjectActivationInheritedGlobal, sealProjectActivationPlan(report)
		return report, nil
	}
	state := document.State
	if exists && status.Packs[0].Runtime == ProjectRuntimeActive && state.Active && state.PackID == pack.ID && state.Version == pack.Version && state.Surface == request.Surface && state.SensitiveLockIdentity == report.SensitiveLockIdentity {
		report.Disposition = ProjectActivationConverged
	} else {
		report.Disposition = ProjectActivationPreviewable
	}
	report.Digest = sealProjectActivationPlan(report)
	return report, nil
}

// ProjectPackRequiresActivation reports whether one installed Pack receipt
// carries personal runtime effects for the selected surface.
func ProjectPackRequiresActivation(lock ProjectLockProposal, packID string, surface Surface) bool {
	if hydrated, err := hydrateProjectLock(lock); err == nil {
		lock = hydrated
	}
	return len(projectActivationCategories(projectLockForPack(lock, packID), surface)) > 0
}

func (f Facade) ApplyProjectActivation(ctx context.Context, request ProjectActivationApplyRequest) (ProjectActivationResult, error) {
	preview := request.Plan
	if preview.projectRoot == "" || preview.packyHome == "" || request.Adapter == nil {
		return ProjectActivationResult{}, errors.New("project activation Apply requires the exact preview and surface adapter")
	}
	if preview.Disposition == ProjectActivationNotRequired {
		return ProjectActivationResult{}, errors.New("project activation is not-required and cannot create empty personal state")
	}
	if preview.Disposition == ProjectActivationInheritedGlobal {
		return ProjectActivationResult{}, errors.New("project activation is inherited-global and cannot create redundant personal state")
	}
	if preview.Disposition == ProjectActivationBlocked {
		return ProjectActivationResult{}, failurecode.Error{Code: failurecode.PlanBlocked, Message: "project activation preview is blocked"}
	}
	fresh, err := f.PreviewProjectActivation(ctx, ProjectActivationRequest{PackID: preview.Pack.ID, Surface: preview.Surface, ProjectRoot: preview.projectRoot, PackyHome: preview.packyHome, Adapter: request.Adapter})
	if err != nil {
		return ProjectActivationResult{}, err
	}
	if fresh.Digest != preview.Digest {
		return ProjectActivationResult{}, failurecode.Error{Code: failurecode.PlanStale, Message: "project activation preview is stale; run the activation preview again"}
	}
	if err := validateProjectActivationApprovals(preview, request.Approvals); err != nil {
		return ProjectActivationResult{}, err
	}
	rootDigest, err := projectActivationRootDigest(preview.projectRoot)
	if err != nil {
		return ProjectActivationResult{}, err
	}
	state := projectActivationState{SchemaVersion: projectActivationDocumentSchemaVersion, PackID: preview.Pack.ID, Version: preview.Pack.Version, CatalogRef: preview.Pack.CatalogRef, Surface: preview.Surface, ProjectRootDigest: rootDigest, SensitiveLockIdentity: preview.SensitiveLockIdentity}
	receipts := make([]projectActivationReceipt, 0, len(preview.Categories))
	for _, category := range preview.Categories {
		receipts = append(receipts, projectActivationReceipt{Category: category.Kind, Digest: preview.Digest, Details: append([]ProjectSensitiveDisclosure(nil), category.Details...)})
	}
	installation, err := LoadProjectInstallation(f.contract, preview.projectRoot)
	if err != nil {
		return ProjectActivationResult{}, err
	}
	scopedInstallation := projectInstallationForPack(installation, preview.Pack.ID)
	verified, err := inspectSurface(ctx, request.Adapter, SurfaceTransition{ObservedAt: f.observationTime(), ProjectRoot: preview.projectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionPresent})
	if err != nil {
		return ProjectActivationResult{}, err
	}
	state.Active = true
	if err := saveProjectActivationRecords(preview.packyHome, preview.projectRoot, state, request.Approvals, receipts); err != nil {
		return ProjectActivationResult{}, err
	}
	readinessPack := projectReadinessPack(scopedInstallation.Lock, preview.Surface, preview.Pack)
	var resolver ExecutableResolver
	if f.activation != nil {
		resolver = f.activation.resolver
	}
	resolutions, unobservedRequirements := observeProjectRequirements(ctx, readinessPack.Requires.Tools, resolver)
	readiness, conditions := evaluateReadiness(readinessEvaluation{
		Pack: readinessPack, Surface: preview.Surface, Scope: ReadinessScopeProject,
		Projections: expectedProjectReadinessProjections(scopedInstallation.Lock.Projections), Resolutions: resolutions, UnobservedRequirements: unobservedRequirements,
		Observation: verified.Readiness, Revision: verified.Revision, ObservedAt: f.observationTime(),
	})
	return ProjectActivationResult{Digest: preview.Digest, Readiness: readiness, Conditions: conditions}, nil
}

func projectActivationCategories(lock ProjectLockProposal, surface Surface) []ProjectActivationCategoryPreview {
	byCategory := map[ProjectActivationCategory][]ProjectSensitiveDisclosure{}
	for _, disclosure := range lock.Sensitive {
		if disclosure.Surface == surface {
			byCategory[disclosure.Category] = append(byCategory[disclosure.Category], disclosure)
		}
	}
	order := []ProjectActivationCategory{ProjectActivationExternalRequirements, ProjectActivationTrust, ProjectActivationAuthentication}
	result := make([]ProjectActivationCategoryPreview, 0, len(order))
	for _, kind := range order {
		details := deduplicateProjectSensitiveDisclosures(byCategory[kind])
		if len(details) != 0 {
			result = append(result, ProjectActivationCategoryPreview{Kind: kind, Details: details, ApprovalRequired: true})
		}
	}
	return result
}

// projectSensitiveDisclosures records every non-declarative concern in the
// portable project lock while the full selected pack is still available.
func projectSensitiveDisclosures(pack Pack, surface Surface) []ProjectSensitiveDisclosure {
	values := []ProjectSensitiveDisclosure{}
	for _, resource := range pack.Resources {
		identity := ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
		for _, tool := range resource.RequiresTools {
			values = append(values, ProjectSensitiveDisclosure{Category: ProjectActivationExternalRequirements, Surface: surface, Resource: identity, Detail: "tool:" + tool})
		}
		for _, permission := range resource.Permissions {
			values = append(values, ProjectSensitiveDisclosure{Category: ProjectActivationTrust, Surface: surface, Resource: identity, Detail: permission})
		}
		for _, mode := range resource.RuntimeModes {
			for _, requirement := range mode.Requirements {
				category := ProjectActivationExternalRequirements
				if requirement.Kind == RuntimeRequirementAuthentication {
					category = ProjectActivationAuthentication
				}
				values = append(values, ProjectSensitiveDisclosure{Category: category, Surface: surface, Resource: identity, Detail: "runtime:" + mode.ID + ":" + string(requirement.Kind) + ":" + requirement.ID})
			}
			for _, authority := range mode.Authorities {
				values = append(values, ProjectSensitiveDisclosure{Category: ProjectActivationTrust, Surface: surface, Resource: identity, Detail: "runtime:" + mode.ID + ":" + string(authority.Kind) + ":" + string(authority.Scope)})
			}
			for _, effect := range mode.Effects {
				if effect.Kind == RuntimeEffectAuthenticationStateChange {
					values = append(values, ProjectSensitiveDisclosure{Category: ProjectActivationAuthentication, Surface: surface, Resource: identity, Detail: "runtime:" + mode.ID + ":" + string(effect.Kind) + ":" + string(effect.Scope)})
				}
			}
		}
	}
	for _, tool := range pack.Requires.Tools {
		values = append(values, ProjectSensitiveDisclosure{Category: ProjectActivationExternalRequirements, Surface: surface, Resource: ResourceIdentity{Kind: "pack", ID: pack.ID}, Detail: "tool:" + tool})
	}
	return deduplicateProjectSensitiveDisclosures(values)
}

func deduplicateProjectSensitiveDisclosures(values []ProjectSensitiveDisclosure) []ProjectSensitiveDisclosure {
	seen := map[string]bool{}
	result := make([]ProjectSensitiveDisclosure, 0, len(values))
	for _, value := range values {
		key := string(value.Category) + "\x00" + string(value.Surface) + "\x00" + value.Resource.String() + "\x00" + value.Detail
		if !seen[key] {
			seen[key] = true
			result = append(result, value)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		left := fmt.Sprintf("%s\x00%d\x00%s\x00%s", result[i].Surface, projectActivationCategoryIndex(result[i].Category), result[i].Resource.String(), result[i].Detail)
		right := fmt.Sprintf("%s\x00%d\x00%s\x00%s", result[j].Surface, projectActivationCategoryIndex(result[j].Category), result[j].Resource.String(), result[j].Detail)
		return left < right
	})
	return result
}

func projectActivationCategoryIndex(category ProjectActivationCategory) int {
	switch category {
	case ProjectActivationExternalRequirements:
		return 3
	case ProjectActivationTrust:
		return 4
	case ProjectActivationAuthentication:
		return 5
	default:
		return 99
	}
}

func projectSensitiveLockIdentity(lock ProjectLockProposal, categories []ProjectActivationCategoryPreview) string {
	surface := Surface("")
	if len(categories) > 0 && len(categories[0].Details) > 0 {
		surface = categories[0].Details[0].Surface
	}
	resources := map[ResourceIdentity]bool{}
	for _, category := range categories {
		for _, detail := range category.Details {
			resources[detail.Resource] = true
		}
	}
	projections := make([]ProjectProjectionPlan, 0)
	for _, projection := range lock.Projections {
		if resources[projection.Resource] && projectProjectionOwnedBySurface(projection, surface) {
			projections = append(projections, projection)
		}
	}
	sort.Slice(projections, func(i, j int) bool {
		return projections[i].Resource.String()+"\x00"+projections[i].Target < projections[j].Resource.String()+"\x00"+projections[j].Target
	})
	sensitive := make([]ProjectSensitiveDisclosure, 0)
	for _, disclosure := range lock.Sensitive {
		if disclosure.Surface == surface {
			sensitive = append(sensitive, disclosure)
		}
	}
	bindings := make([]LifecycleBinding, 0)
	for _, binding := range lock.Bindings {
		if binding.Surface == surface {
			bindings = append(bindings, binding)
		}
	}
	data, _ := json.Marshal(struct {
		Sensitive   []ProjectSensitiveDisclosure       `json:"sensitive"`
		Bindings    []LifecycleBinding                 `json:"bindings"`
		Modes       []OptionalMode                     `json:"modes"`
		Projections []ProjectProjectionPlan            `json:"sensitive_projections"`
		Categories  []ProjectActivationCategoryPreview `json:"categories"`
	}{sensitive, bindings, lock.Modes, projections, categories})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func projectProjectionOwnedBySurface(projection ProjectProjectionPlan, surface Surface) bool {
	return projection.Surface == surface
}

// projectActivationSeal is what a ProjectActivationPlan digest seals. It keeps
// the field layout of the schema 3 activation preview document, so the
// digests that Packy Home approvals record stay valid. The project root,
// digest, and readiness fields are always zero.
type projectActivationSeal struct {
	SchemaVersion         int                                `json:"schema_version"`
	Report                string                             `json:"report"`
	DryRun                bool                               `json:"dry_run"`
	ProjectRoot           string                             `json:"project_root"`
	Pack                  ProjectManifestPack                `json:"pack"`
	Surface               Surface                            `json:"surface"`
	RuntimeRequired       bool                               `json:"runtime_required"`
	Disposition           ProjectActivationDisposition       `json:"disposition"`
	Categories            []ProjectActivationCategoryPreview `json:"categories"`
	SensitiveLockIdentity string                             `json:"sensitive_lock_identity"`
	RuntimeEffects        []ProjectRuntimeEffectStatus       `json:"runtime_effects"`
	Digest                string                             `json:"digest"`
	ExpectedReadiness     ReadinessStatus                    `json:"expected_readiness"`
	Conditions            []ReadinessCondition               `json:"conditions"`
}

func sealProjectActivationPlan(plan ProjectActivationPlan) string {
	data, _ := json.Marshal(struct {
		Preview projectActivationSeal `json:"preview"`
		CatalogRef
	}{Preview: projectActivationSeal{
		SchemaVersion: 3, Report: "project-activation-preview", DryRun: true, Pack: plan.Pack, Surface: plan.Surface,
		RuntimeRequired: plan.RuntimeRequired, Disposition: plan.Disposition, Categories: plan.Categories,
		SensitiveLockIdentity: plan.SensitiveLockIdentity, RuntimeEffects: plan.RuntimeEffects,
	}, CatalogRef: plan.Pack.CatalogRef})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateProjectActivationApprovals(preview ProjectActivationPlan, approvals []ProjectActivationApproval) error {
	if len(approvals) != len(preview.Categories) {
		return errors.New("project activation requires one exact approval for every disclosed category")
	}
	want := map[ProjectActivationCategory]bool{}
	for _, category := range preview.Categories {
		want[category.Kind] = true
	}
	for _, approval := range approvals {
		if !want[approval.Category] || approval.Digest != preview.Digest {
			return errors.New("project activation approval does not match the exact preview")
		}
		delete(want, approval.Category)
	}
	if len(want) != 0 {
		return errors.New("project activation is missing a disclosed category approval")
	}
	return nil
}

func projectActivationRootDigest(projectRoot string) (string, error) {
	abs, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(filepath.Clean(canonical)))
	return hex.EncodeToString(sum[:]), nil
}

func projectActivationDirectory(packyHome, projectRoot string) (string, error) {
	digest, err := projectActivationRootDigest(projectRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(packyHome, "projects", digest), nil
}

func loadProjectActivationDocumentForSurface(packyHome, projectRoot, packID string, surface Surface) (projectActivationDocument, bool, error) {
	if err := ValidateSurface(surface); err != nil {
		return projectActivationDocument{}, false, err
	}
	directory, err := projectActivationDirectory(packyHome, projectRoot)
	if err != nil {
		return projectActivationDocument{}, false, err
	}
	data, err := os.ReadFile(filepath.Join(directory, projectActivationStateFile(packID, surface)))
	if errors.Is(err, fs.ErrNotExist) {
		return projectActivationDocument{}, false, nil
	}
	if err != nil {
		return projectActivationDocument{}, false, err
	}
	var document projectActivationDocument
	if err := strictDecode(data, &document); err != nil {
		return projectActivationDocument{}, false, fmt.Errorf("decode project activation state: %w", err)
	}
	rootDigest, err := projectActivationRootDigest(projectRoot)
	if err != nil {
		return projectActivationDocument{}, false, err
	}
	if document.SchemaVersion < projectActivationDocumentSchemaVersion {
		return projectActivationDocument{}, false, fmt.Errorf("personal project activation at schema_version %d does not name its catalog; follow %s to reactivate it", document.SchemaVersion, CatalogAdoptionGuide)
	}
	if document.SchemaVersion != projectActivationDocumentSchemaVersion || document.State.SchemaVersion != projectActivationDocumentSchemaVersion || !document.State.CatalogRef.paired() || document.State.Surface != surface || document.State.ProjectRootDigest != rootDigest || document.SensitiveLockIdentity == "" || document.SensitiveLockIdentity != document.State.SensitiveLockIdentity || len(document.Approvals) == 0 || len(document.Approvals) != len(document.Receipts) {
		return projectActivationDocument{}, false, errors.New("project activation state is incomplete or unsupported")
	}
	approvalDigests := map[ProjectActivationCategory]string{}
	for _, approval := range document.Approvals {
		if !validProjectActivationCategory(approval.Category) || approval.Digest == "" || approvalDigests[approval.Category] != "" {
			return projectActivationDocument{}, false, errors.New("project activation approvals are incomplete or duplicated")
		}
		approvalDigests[approval.Category] = approval.Digest
	}
	receipts := map[ProjectActivationCategory]bool{}
	for _, receipt := range document.Receipts {
		canonicalDetails := deduplicateProjectSensitiveDisclosures(receipt.Details)
		validDetails := len(receipt.Details) > 0 && digestJSON(canonicalDetails) == digestJSON(receipt.Details)
		for _, detail := range receipt.Details {
			validDetails = validDetails && detail.Category == receipt.Category && detail.Surface == surface && detail.Detail != ""
		}
		if receipts[receipt.Category] || approvalDigests[receipt.Category] == "" || receipt.Digest != approvalDigests[receipt.Category] || !validDetails {
			return projectActivationDocument{}, false, errors.New("project activation receipts do not match exact approvals")
		}
		receipts[receipt.Category] = true
	}
	return document, true, nil
}

func saveProjectActivationRecords(packyHome, projectRoot string, state projectActivationState, approvals []ProjectActivationApproval, receipts []projectActivationReceipt) error {
	if err := ValidateSurface(state.Surface); err != nil {
		return err
	}
	directory, err := projectActivationDirectory(packyHome, projectRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	document := projectActivationDocument{
		SchemaVersion: projectActivationDocumentSchemaVersion, State: state, Approvals: approvals, Receipts: receipts,
		SensitiveLockIdentity: state.SensitiveLockIdentity,
	}
	data, err := json.Marshal(document)
	if err != nil {
		return err
	}
	return writeProjectActivationRecord(filepath.Join(directory, projectActivationStateFile(state.PackID, state.Surface)), data)
}

// ProjectActivationsFromCatalog returns every active personal project
// activation under packyHome whose state names the catalog repository.
func ProjectActivationsFromCatalog(packyHome, repository string) ([]ActivationIntent, error) {
	paths, err := filepath.Glob(filepath.Join(packyHome, "projects", "*", "state-*.json"))
	if err != nil {
		return nil, err
	}
	var activations []ActivationIntent
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var document struct {
			State projectActivationState `json:"state"`
		}
		if err := json.Unmarshal(data, &document); err != nil {
			return nil, fmt.Errorf("decode personal project activation %s: %w", path, err)
		}
		if state := document.State; state.Active && state.CatalogRef.Repository == repository {
			activations = append(activations, ActivationIntent{PackID: state.PackID, Surface: state.Surface, Version: state.Version, CatalogRef: state.CatalogRef, Active: true})
		}
	}
	return activations, nil
}

// ProjectLockFromCatalog returns every receipt in the lock of projectRoot
// whose catalog reference names the catalog repository. A project without a
// lock has none.
func ProjectLockFromCatalog(contract projectcontract.Store, projectRoot, repository string) ([]ActivationIntent, error) {
	lock, exists, err := readExistingProjectLock(contract, projectRoot)
	if err != nil || !exists {
		return nil, err
	}
	var locked []ActivationIntent
	for _, receipt := range lock.Receipts {
		if receipt.Pack.CatalogRef.Repository == repository {
			locked = append(locked, ActivationIntent{PackID: receipt.Pack.ID, Surface: receipt.Surface, Version: receipt.Pack.Version, CatalogRef: receipt.Pack.CatalogRef})
		}
	}
	return locked, nil
}

func projectActivationStateFile(packID string, surface Surface) string {
	return "state-" + packID + "-" + string(surface) + ".json"
}

func writeProjectActivationRecord(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return fmt.Errorf("project activation record %s is unsafe", filepath.Base(path))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return atomicWriteState(path, append(data, '\n'))
}
