package lifecycle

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
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

type ProjectUninstallRequest struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
	Contract    projectcontract.Store
	Force       bool
	ObservedAt  time.Time
}

type ProjectUninstallScope string

const (
	ProjectUninstallSurface ProjectUninstallScope = "surface"
	ProjectUninstallPack    ProjectUninstallScope = "pack"
)

// ProjectUninstallPlan is the Preview of one project uninstall. Observation
// seals it, so Apply proceeds only while the project still matches the plan a
// person approved.
type ProjectUninstallPlan struct {
	ProjectRoot    string
	Pack           ProjectManifestPack
	Surface        pack.Surface
	Scope          ProjectUninstallScope
	Force          bool
	Projections    []ProjectProjectionStatus
	ForcedRemovals []ProjectProjectionStatus
	Contracts      []string
	Blockers       []ProjectInstallBlocker
	Disposition    ProjectInstallDisposition
	Observation    string
	projectRoot    string
	request        ProjectUninstallRequest
	actions        []ProjectionAction
}

// sealedProjectUninstallPlan is the document whose digest seals a
// ProjectUninstallPlan.
type sealedProjectUninstallPlan struct {
	SchemaVersion  int                       `json:"schema_version"`
	Report         string                    `json:"report"`
	DryRun         bool                      `json:"dry_run"`
	ProjectRoot    string                    `json:"project_root"`
	Pack           ProjectManifestPack       `json:"pack"`
	Surface        pack.Surface              `json:"surface,omitempty"`
	Scope          ProjectUninstallScope     `json:"scope"`
	Force          bool                      `json:"force"`
	Projections    []ProjectProjectionStatus `json:"projections"`
	ForcedRemovals []ProjectProjectionStatus `json:"forced_removals"`
	Contracts      []string                  `json:"contracts"`
	Blockers       []ProjectInstallBlocker   `json:"blockers"`
	Disposition    ProjectInstallDisposition `json:"disposition"`
	Observation    string                    `json:"observation"`
}

// ProjectUninstallEffect is one project file an uninstall changes or removes.
type ProjectUninstallEffect struct {
	Kind, Target, Description, Change string
}

type ProjectUninstallNotActionableError struct{ Disposition ProjectInstallDisposition }

func (e ProjectUninstallNotActionableError) Error() string {
	return fmt.Sprintf("project uninstall preview is not actionable: %s", e.Disposition)
}

func (ProjectUninstallNotActionableError) FailureCode() failurecode.Code {
	return failurecode.PlanBlocked
}

func PreviewProjectUninstall(ctx context.Context, request ProjectUninstallRequest, adapters map[pack.Surface]SurfaceAdapter) (ProjectUninstallPlan, error) {
	report := ProjectUninstallPlan{
		ProjectRoot: "<project-root>", projectRoot: request.ProjectRoot, request: request,
		Contracts: []string{"PACKY-NOTICES.md", "packy.json", "packy.lock.json"}, Blockers: []ProjectInstallBlocker{},
		Force: request.Force, ForcedRemovals: []ProjectProjectionStatus{},
	}
	if request.Surface != "" {
		if err := pack.ValidateSurface(request.Surface); err != nil {
			return report, err
		}
	}
	if request.ProjectRoot == "" || request.Contract == nil || request.PackID == "" || len(adapters) == 0 {
		return report, errors.New("project uninstall preview requires the project root, contract store, pack, and adapters")
	}
	installation, err := LoadProjectInstallation(request.Contract, request.ProjectRoot)
	if failurecode.Of(err) == failurecode.NotInstalled {
		lock, lockErr := request.Contract.Stat(request.ProjectRoot, projectcontract.Lock)
		if lockErr != nil {
			return report, lockErr
		}
		if !lock.Exists {
			return convergedProjectUninstall(report), nil
		}
	}
	if err != nil {
		return report, err
	}
	p, installed := findProjectManifestPack(installation.Manifest.Packs, request.PackID)
	if !installed {
		return convergedProjectUninstall(report), nil
	}
	report.Pack = p
	surfaces := p.Surfaces
	if request.Surface == "" {
		report.Scope = ProjectUninstallPack
	} else {
		if !projectSupportsSurface(p.Surfaces, request.Surface) {
			return convergedProjectUninstall(report), nil
		}
		report.Scope, report.Surface = ProjectUninstallSurface, request.Surface
		surfaces = []pack.Surface{request.Surface}
	}
	// A resource shared by several surfaces has one projection per surface, so
	// each surface needs its own observation.
	scopedInstallation := projectInstallationForPack(installation, p.ID)
	retainedLock := installation.Lock
	requirementSatisfied := true
	type surfaceProjection struct {
		surface    pack.Surface
		projection ObservedProjection
	}
	var observed []surfaceProjection
	for _, surface := range surfaces {
		adapter := adapters[surface]
		if adapter == nil {
			return report, fmt.Errorf("project uninstall preview requires an adapter for CLI surface %q", surface)
		}
		status, err := InspectProjectStatus(ctx, ProjectStatusRequest{
			ProjectRoot: request.ProjectRoot, Contract: request.Contract, PackID: p.ID, Surface: surface, RequireInstalled: true,
			Adapters: map[pack.Surface]SurfaceAdapter{surface: adapter}, ObservedAt: request.ObservedAt,
		})
		if err != nil {
			return report, err
		}
		if len(status.Packs) != 1 {
			return report, errors.New("project uninstall could not identify one exact installed surface")
		}
		report.Projections = append(report.Projections, status.Packs[0].Projections...)
		// Removing an owned projection can resolve a discovery conflict. Discovery
		// grants no authority over the other tree and must not prevent safe cleanup.
		// Projection drift is re-evaluated below against the planned removals.
		for _, blocker := range status.Packs[0].Blockers {
			if blocker.Code == "host_discovery_conflict" || blocker.Code == "project_drift" && blocker.Resource != (pack.ResourceIdentity{}) {
				continue
			}
			report.Blockers = append(report.Blockers, blocker)
		}
		requirementSatisfied = requirementSatisfied && status.Packs[0].RequirementSatisfied
		observation, err := inspectSurface(ctx, adapter, SurfaceTransition{
			ProjectRoot: request.ProjectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionAbsent, ObservedAt: request.ObservedAt,
		})
		if err != nil {
			return report, err
		}
		uninstallStatuses, err := projectProjectionStatusesFromObservation(request.ProjectRoot, scopedInstallation.Lock, observation, surface, p.ID, ProjectInspectionScopeWorkstation)
		if err != nil {
			return report, err
		}
		if !sameProjectProjectionStatuses(status.Packs[0].Projections, uninstallStatuses) {
			return report, errors.New("project uninstall adapter returned inconsistent portable ownership evidence")
		}
		for _, projection := range observation.Projections {
			observed = append(observed, surfaceProjection{surface: surface, projection: projection})
		}
		retainedLock.Projections = withoutProjectSurface(retainedLock.Projections, surface)
	}
	actions := make([]ProjectionAction, 0, len(observed)+3)
	retainedTargets := map[string]bool{}
	for _, projection := range retainedLock.Projections {
		retainedTargets[projection.Resource.String()+"\x00"+filepath.Clean(projection.Target)] = true
	}
	projectionKey := func(surface pack.Surface, resource, target string) string {
		return string(surface) + "\x00" + resource + "\x00" + target
	}
	statuses := make(map[string]ProjectProjectionStatus, len(report.Projections))
	for _, projection := range report.Projections {
		statuses[projectionKey(projection.Surface, projection.Resource.String(), projection.Target)] = projection
	}
	forcedUninstall := "packy uninstall " + p.ID
	if request.Surface != "" {
		forcedUninstall += " --surface " + string(request.Surface)
	}
	forcedUninstall += " --force"
	removed := map[string]bool{}
	for _, observedProjection := range observed {
		projection := observedProjection.projection
		target, targetErr := RelativeProjectTarget(request.ProjectRoot, projection.Action.Target)
		if targetErr != nil {
			return report, targetErr
		}
		if retainedTargets[projection.ID+"\x00"+filepath.Clean(target)] {
			continue
		}
		key := projectionKey(observedProjection.surface, projection.ID, filepath.ToSlash(filepath.Clean(target)))
		removed[key] = true
		action := projection.Action
		if projected, found := statuses[key]; found && projected.Health != "verified" {
			repair := projectTargetRepair(request.ProjectRoot, projected.Target, projectRepairCommand(p.ID, projected.Surface))
			forceable, unsafe := forcedProjectRemoval(request.ProjectRoot, projected.Health, action)
			if unsafe {
				report.Blockers = append(report.Blockers, ProjectInstallBlocker{Code: "unsafe_path", Resource: projected.Resource, Target: projected.Target, Detail: "the drifted target or one of its ancestors is a link or another unsafe filesystem object", Remediation: "remove the unsafe link or non-directory project path before uninstalling"})
			}
			switch {
			case forceable && request.Force:
				report.ForcedRemovals = append(report.ForcedRemovals, projected)
				if projected.Health == "missing" {
					continue
				}
				// Bind the forced deletion to the exact drifted bytes this preview observed.
				action.Precondition = projection.ObservedFingerprint
			case forceable:
				report.Blockers = append(report.Blockers, projectUninstallDriftBlocker(projected, repair+" to restore it, or "+forcedUninstall+" to remove it"))
			default:
				report.Blockers = append(report.Blockers, projectUninstallDriftBlocker(projected, repair))
			}
		}
		actions = append(actions, action)
	}
	for _, projection := range report.Projections {
		if projection.Health != "verified" && !removed[projectionKey(projection.Surface, projection.Resource.String(), projection.Target)] {
			report.Blockers = append(report.Blockers, projectUninstallDriftBlocker(projection, projectTargetRepair(request.ProjectRoot, projection.Target, projectRepairCommand(p.ID, projection.Surface))))
		}
	}
	actions, err = coalesceProjectRemovalActions(actions)
	if err != nil {
		return report, err
	}
	manifestPath := filepath.Join(request.ProjectRoot, string(projectcontract.Manifest))
	lockPath := filepath.Join(request.ProjectRoot, string(projectcontract.Lock))
	manifestBefore := contractFingerprint(request.Contract, request.ProjectRoot, projectcontract.Manifest)
	lockBefore := contractFingerprint(request.Contract, request.ProjectRoot, projectcontract.Lock)
	if report.Scope == ProjectUninstallSurface && len(removeProjectSurface(p.Surfaces, request.Surface)) > 0 {
		p = withoutProjectSurfaceIntent(p, request.Surface)
		noticeAction, noticeBlockers, noticeErr := planProjectNoticeRemoval(request.Contract, request.ProjectRoot, p, request.Surface, installation.Lock)
		if noticeErr != nil {
			return report, noticeErr
		}
		report.Blockers = append(report.Blockers, noticeBlockers...)
		if len(noticeBlockers) == 0 {
			actions = append(actions, noticeAction)
		}
		retainedLock.Receipts = removeProjectReceipt(retainedLock.Receipts, p.ID, request.Surface)
		retainedLock, err = hydrateProjectLock(retainedLock)
		if err != nil {
			return report, err
		}
		retainedLock = filterProjectLockMetadataToReceipts(retainedLock)
		report.Pack = p
		manifest := installation.Manifest
		manifest.Packs = replaceProjectManifestPack(manifest.Packs, p)
		manifestData, marshalErr := marshalProjectManifest(manifest)
		if marshalErr != nil {
			return report, marshalErr
		}
		retainedLock.ManifestSHA256 = fingerprintProjectBytes(manifestData)
		lockData, marshalErr := marshalProjectLock(retainedLock)
		if marshalErr != nil {
			return report, marshalErr
		}
		actions = append(actions,
			ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Content: string(manifestData), FileMode: 0o644, Precondition: manifestBefore, Description: "remove the selected project surface intent"},
			ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Content: string(lockData), FileMode: 0o644, Precondition: lockBefore, Description: "publish the remaining project receipts"},
		)
	} else {
		noticeAction, noticeBlockers, noticeErr := planProjectNoticeRemoval(request.Contract, request.ProjectRoot, p, request.Surface, installation.Lock)
		if noticeErr != nil {
			return report, noticeErr
		}
		report.Blockers = append(report.Blockers, noticeBlockers...)
		if len(noticeBlockers) == 0 {
			actions = append(actions, noticeAction)
		}
		if len(installation.Manifest.Packs) > 1 {
			manifest := installation.Manifest
			manifest.Packs = removeProjectManifestPack(manifest.Packs, p.ID)
			manifestData, marshalErr := marshalProjectManifest(manifest)
			if marshalErr != nil {
				return report, marshalErr
			}
			remainingLock, retainErr := projectLockWithoutPack(installation.Lock, p.ID)
			if retainErr != nil {
				return report, retainErr
			}
			remainingLock.ManifestSHA256 = fingerprintProjectBytes(manifestData)
			lockData, marshalErr := marshalProjectLock(remainingLock)
			if marshalErr != nil {
				return report, marshalErr
			}
			actions = append(actions,
				ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Content: string(manifestData), FileMode: 0o644, Precondition: manifestBefore, Description: "remove one direct Pack from the project manifest"},
				ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Content: string(lockData), FileMode: 0o644, Precondition: lockBefore, Description: "publish the remaining independent Pack receipts"},
			)
		} else {
			actions = append(actions,
				ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Mode: ProjectionDeleteTarget, Precondition: manifestBefore, Description: "remove the project pack manifest"},
				ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Mode: ProjectionDeleteTarget, Precondition: lockBefore, Description: "remove the project pack lock after all owned projections verify absent"},
			)
		}
	}
	report.Blockers = deduplicateProjectUninstallBlockers(report.Blockers)
	report.Disposition = ProjectInstallPreviewable
	// Force waives the installed requirement because every drift it accepts is a
	// planned removal, and any other unhealthy state still reports its own blocker.
	if len(report.Blockers) > 0 || !requirementSatisfied && !report.Force {
		report.Disposition = ProjectInstallBlocked
	}
	report.actions = actions
	report.Observation = sealProjectUninstallPreview(report)
	return report, nil
}

// RepreviewProjectUninstall previews the exact request of plan again against
// the project as it is now.
func RepreviewProjectUninstall(ctx context.Context, plan ProjectUninstallPlan, adapters map[pack.Surface]SurfaceAdapter) (ProjectUninstallPlan, error) {
	return PreviewProjectUninstall(ctx, plan.request, adapters)
}

// Effects lists the project files plan changes or removes, each target
// relative to the project root.
func (p ProjectUninstallPlan) Effects() ([]ProjectUninstallEffect, error) {
	var effects []ProjectUninstallEffect
	for _, action := range p.actions {
		target, err := RelativeProjectTarget(p.projectRoot, action.Target)
		if err != nil {
			return nil, err
		}
		change := "changed"
		if action.Mode == ProjectionDeleteTarget {
			change = "removed"
		}
		effects = append(effects, ProjectUninstallEffect{Kind: string(action.Kind), Target: target, Description: action.Description, Change: change})
	}
	return effects, nil
}

// convergedProjectUninstall reports a Pack, or one surface of it, that the project
// does not declare, with empty projections and contracts, keeping the requested
// surface as the scope.
func convergedProjectUninstall(report ProjectUninstallPlan) ProjectUninstallPlan {
	report.Pack = ProjectManifestPack{ID: report.request.PackID}
	report.Surface, report.Scope = report.request.Surface, ProjectUninstallPack
	if report.Surface != "" {
		report.Scope = ProjectUninstallSurface
	}
	report.Projections, report.Contracts, report.Disposition = []ProjectProjectionStatus{}, []string{}, ProjectInstallConverged
	report.Observation = sealProjectUninstallPreview(report)
	return report
}

func projectUninstallDriftBlocker(projection ProjectProjectionStatus, remediation string) ProjectInstallBlocker {
	return ProjectInstallBlocker{Code: "project_drift", Resource: projection.Resource, Target: projection.Target, Detail: "the installed project projection is " + projection.Health, Remediation: remediation}
}

// forcedProjectRemoval reports whether Force may remove an unhealthy projection.
// Only a whole receipt-owned target qualifies: a shared marked-file contribution
// cannot be separated from foreign edits, and an unsafe path may lead outside
// the receipt. A missing target needs no deletion, only its receipt removed.
func forcedProjectRemoval(projectRoot, health string, action ProjectionAction) (forceable, unsafe bool) {
	if action.Kind == ActionInstructionFile || action.Kind == ActionClaudeProjectInstruction {
		return false, false
	}
	switch health {
	case "missing":
		_, err := os.Lstat(action.Target)
		return errors.Is(err, fs.ErrNotExist), false
	case "drifted":
		if action.Mode != ProjectionDeleteTarget {
			return false, false
		}
		if validateProjectTargetPath(projectRoot, action.Target) != nil {
			return false, true
		}
		return true, false
	}
	return false, false
}

func removeProjectReceipt(receipts []receipt.InstalledPackReceipt, packID string, surface pack.Surface) []receipt.InstalledPackReceipt {
	result := make([]receipt.InstalledPackReceipt, 0, len(receipts)-1)
	for _, receipt := range receipts {
		if receipt.Pack.ID != packID || receipt.Surface != surface {
			result = append(result, receipt)
		}
	}
	return result
}

func filterProjectLockMetadataToReceipts(lock ProjectLockProposal) ProjectLockProposal {
	owns := func(resource pack.ResourceIdentity, surface pack.Surface) bool {
		for _, receipt := range lock.Receipts {
			if receipt.Surface != surface {
				continue
			}
			for _, candidate := range receipt.Resources {
				if candidate == resource {
					return true
				}
			}
		}
		return false
	}
	bindings := make([]receipt.LifecycleBinding, 0, len(lock.Bindings))
	for _, binding := range lock.Bindings {
		if owns(pack.ResourceIdentity{Kind: binding.Kind, ID: binding.ID}, binding.Surface) {
			bindings = append(bindings, binding)
		}
	}
	lock.Bindings = bindings
	degradations := make([]LifecycleExclusion, 0, len(lock.Degradations))
	for _, degradation := range lock.Degradations {
		resource, err := pack.ParseResourceIdentity(degradation.ID)
		if degradation.ResourceKind == "" || err == nil && owns(resource, degradation.Surface) {
			degradations = append(degradations, degradation)
		}
	}
	lock.Degradations = degradations
	sensitive := make([]receipt.ProjectSensitiveDisclosure, 0, len(lock.Sensitive))
	for _, disclosure := range lock.Sensitive {
		keep := owns(disclosure.Resource, disclosure.Surface)
		if disclosure.Resource.Kind == "pack" {
			for _, receipt := range lock.Receipts {
				keep = keep || receipt.Pack.ID == disclosure.Resource.ID && receipt.Surface == disclosure.Surface
			}
		}
		if keep {
			sensitive = append(sensitive, disclosure)
		}
	}
	lock.Sensitive = sensitive
	return lock
}

func coalesceProjectRemovalActions(actions []ProjectionAction) ([]ProjectionAction, error) {
	result := make([]ProjectionAction, 0, len(actions))
	groups := map[string]int{}
	originals := map[string]string{}
	for _, action := range actions {
		composable := action.Kind == ActionInstructionFile || action.Kind == ActionClaudeProjectInstruction
		if !composable {
			result = append(result, action)
			continue
		}
		key := string(action.Surface) + "\x00" + filepath.Clean(action.Target)
		index, grouped := groups[key]
		if !grouped {
			data, err := os.ReadFile(action.Target)
			if err != nil {
				return nil, err
			}
			originals[key] = string(data)
			groups[key] = len(result)
			result = append(result, action)
			index = len(result) - 1
		}
		removed, ok := removedProjectContribution(originals[key], action.Content)
		if !ok {
			return nil, fmt.Errorf("project removal action %s does not describe one exact contribution", action.ID)
		}
		combined := strings.Replace(result[index].Content, removed, "", 1)
		if !grouped {
			combined = strings.Replace(originals[key], removed, "", 1)
		}
		result[index].Content = combined
		result[index].Mode = ProjectionRemoveContent
		if strings.TrimSpace(combined) == "" {
			result[index].Content, result[index].Mode = "", ProjectionDeleteTarget
		}
	}
	return result, nil
}

func removedProjectContribution(original, remaining string) (string, bool) {
	prefix := 0
	for prefix < len(original) && prefix < len(remaining) && original[prefix] == remaining[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(original)-prefix && suffix < len(remaining)-prefix && original[len(original)-1-suffix] == remaining[len(remaining)-1-suffix] {
		suffix++
	}
	if len(original)-prefix-suffix <= 0 || original[:prefix]+original[len(original)-suffix:] != remaining {
		return "", false
	}
	return original[prefix : len(original)-suffix], true
}

func removeProjectManifestPack(packs []ProjectManifestPack, packID string) []ProjectManifestPack {
	result := make([]ProjectManifestPack, 0, len(packs)-1)
	for _, pack := range packs {
		if pack.ID != packID {
			result = append(result, pack)
		}
	}
	return result
}

func projectLockWithoutPack(lock ProjectLockProposal, packID string) (ProjectLockProposal, error) {
	receipts := make([]receipt.InstalledPackReceipt, 0, len(lock.Receipts))
	for _, receipt := range lock.Receipts {
		if receipt.Pack.ID != packID {
			receipts = append(receipts, receipt)
		}
	}
	lock.Receipts = receipts
	hydrated, err := hydrateProjectLock(lock)
	if err != nil {
		return ProjectLockProposal{}, err
	}
	return filterProjectLockMetadataToReceipts(hydrated), nil
}

func removeProjectSurface(surfaces []pack.Surface, removed pack.Surface) []pack.Surface {
	result := make([]pack.Surface, 0, len(surfaces))
	for _, surface := range surfaces {
		if surface != removed {
			result = append(result, surface)
		}
	}
	return sortedProjectSurfaces(result)
}

func withoutProjectSurface(projections []ProjectProjectionPlan, surface pack.Surface) []ProjectProjectionPlan {
	result := make([]ProjectProjectionPlan, 0, len(projections))
	for _, projection := range projections {
		if projection.Surface == surface {
			continue
		}
		result = append(result, projection)
	}
	return result
}

// BeginProjectUninstall takes the guard of the project of plan for an
// uninstall through adapters, as BeginProjectApply does for an install.
func BeginProjectUninstall(ctx context.Context, packyHome string, plan ProjectUninstallPlan, adapters map[pack.Surface]SurfaceAdapter) (*ProjectApply, error) {
	if len(adapters) == 0 || packyHome == "" || plan.projectRoot == "" {
		return nil, errors.New("project uninstall Apply requires the exact preview, adapters, and Packy Home")
	}
	return beginProjectApply(ctx, packyHome, plan.projectRoot, NewProjectSurfaceAdapterSet(adapters))
}

// WriteUninstall journals and applies the removals of plan, verifies them, and
// last writes or removes the lock. A failed write or verification restores the
// project.
func (a *ProjectApply) WriteUninstall(ctx context.Context, contract projectcontract.Store, plan ProjectUninstallPlan) error {
	nonLock, lockAction, err := plan.splitLock()
	if err != nil {
		return err
	}
	forward := append(append([]ProjectionAction(nil), nonLock...), lockAction)
	rollback, err := captureMutationRollback(plan.projectRoot, contract, forward)
	if err != nil {
		return err
	}
	if err := rollback.plan(forward, lockAction.Target); err != nil {
		return err
	}
	if err := beginProjectApplyJournal(a.packyHome, plan.projectRoot, "uninstall", plan.Pack.ID, rollback); err != nil {
		return err
	}
	a.rollback = rollback
	if actionErr := rollback.apply(ctx, a.adapter, nonLock); actionErr != nil {
		return a.Restore(ctx, actionErr)
	}
	if err := verifyProjectUninstallActions(contract, plan.projectRoot, nonLock); err != nil {
		return a.Restore(ctx, err)
	}
	if actionErr := rollback.apply(ctx, a.adapter, []ProjectionAction{lockAction}); actionErr != nil {
		return a.Restore(ctx, actionErr)
	}
	return nil
}

// VerifyProjectUninstall verifies that the lock of the project of plan was
// removed or rewritten as plan describes.
func VerifyProjectUninstall(contract projectcontract.Store, plan ProjectUninstallPlan) error {
	_, lockAction, err := plan.splitLock()
	if err != nil {
		return err
	}
	if lockAction.Mode != ProjectionDeleteTarget {
		return verifyContractFile(contract, plan.projectRoot, projectcontract.Lock, []byte(lockAction.Content), fs.FileMode(lockAction.FileMode))
	}
	lock, err := contract.Stat(plan.projectRoot, projectcontract.Lock)
	if err == nil && lock.Exists {
		err = ErrVerificationFailed
	}
	return err
}

// RemoveEmptyParents removes the project directories that the removals of
// plan left empty.
func (p ProjectUninstallPlan) RemoveEmptyParents() {
	RemoveEmptyParents(p.projectRoot, p.actions)
}

// splitLock splits the actions of plan into the removals before the lock and
// the final write or removal of the lock.
func (p ProjectUninstallPlan) splitLock() ([]ProjectionAction, ProjectionAction, error) {
	for i, action := range p.actions {
		if action.Kind == ActionProjectLockFile {
			return append([]ProjectionAction(nil), p.actions[:i]...), action, nil
		}
	}
	return nil, ProjectionAction{}, errors.New("project uninstall plan omitted the final lock removal")
}

// RemoveEmptyParents removes each real directory between a deleted target and
// boundary that the deletion left empty; boundary itself stays. os.Remove
// refuses a non-empty directory, so other content and its parents stay.
func RemoveEmptyParents(boundary string, actions []ProjectionAction) {
	root := filepath.Clean(boundary)
	for _, action := range actions {
		if action.Mode != ProjectionDeleteTarget {
			continue
		}
		for directory := filepath.Dir(action.Target); strings.HasPrefix(directory, root+string(filepath.Separator)); directory = filepath.Dir(directory) {
			info, err := os.Lstat(directory)
			if err != nil || !info.IsDir() || os.Remove(directory) != nil {
				break
			}
		}
	}
}

func planProjectNoticeRemoval(contract projectcontract.Store, projectRoot string, p ProjectManifestPack, surface pack.Surface, lock ProjectLockProposal) (ProjectionAction, []ProjectInstallBlocker, error) {
	data, err := contract.Read(projectRoot, projectcontract.Notices)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution is missing", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
		}
		return ProjectionAction{}, nil, err
	}
	notices, err := contract.Stat(projectRoot, projectcontract.Notices)
	if err != nil {
		return ProjectionAction{}, nil, err
	}
	if !notices.Regular {
		return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the project notices target or mode differs from the lock", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
	}
	surfaces := []pack.Surface{surface}
	if surface == "" {
		surfaces = append([]pack.Surface(nil), p.Surfaces...)
	}
	remaining := string(data)
	for _, target := range surfaces {
		start, end := projectcontract.NoticeMarkers(p.ID, string(target))
		fragment, found := projectcontract.ExtractNotice(remaining, start, end)
		lockedNotice, receiptFound := projectNoticeReceiptProjection(lock.Receipts, p.ID, target)
		if !found || !receiptFound || fingerprintProjectBytes([]byte(fragment)) != lockedNotice.Digest || strings.Count(remaining, start) != 1 || strings.Count(remaining, end) != 1 {
			return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution differs from the lock", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
		}
		remaining = strings.Replace(remaining, fragment, "", 1)
	}
	action := ProjectionAction{ID: "project-contract:notices", Kind: ActionProjectNoticesFile, Target: filepath.Join(projectRoot, string(projectcontract.Notices)), Content: remaining, FileMode: uint32(notices.Mode), Precondition: fingerprintProjectBytes(data), Description: "remove the exact project Packy notice contribution"}
	if strings.TrimSpace(remaining) == "" {
		action.Content, action.Mode = "", ProjectionDeleteTarget
	}
	return action, nil, nil
}

func sealProjectUninstallPreview(plan ProjectUninstallPlan) string {
	data, _ := json.Marshal(struct {
		Report  sealedProjectUninstallPlan
		Actions []ProjectionAction
	}{Report: sealedProjectUninstallPlan{
		SchemaVersion: 3, Report: "project-uninstall-preview", DryRun: true,
		ProjectRoot: plan.ProjectRoot, Pack: plan.Pack, Surface: plan.Surface, Scope: plan.Scope, Force: plan.Force,
		Projections: plan.Projections, ForcedRemovals: plan.ForcedRemovals, Contracts: plan.Contracts, Blockers: plan.Blockers, Disposition: plan.Disposition,
	}, Actions: plan.actions})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sameProjectProjectionStatuses(left, right []ProjectProjectionStatus) bool {
	l, _ := json.Marshal(left)
	r, _ := json.Marshal(right)
	return string(l) == string(r)
}

func deduplicateProjectUninstallBlockers(blockers []ProjectInstallBlocker) []ProjectInstallBlocker {
	seen := map[string]bool{}
	result := make([]ProjectInstallBlocker, 0, len(blockers))
	for _, blocker := range blockers {
		key := blocker.Code + "\x00" + blocker.Resource.String() + "\x00" + blocker.Target + "\x00" + blocker.Detail
		if !seen[key] {
			seen[key] = true
			result = append(result, blocker)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Code != result[j].Code {
			return result[i].Code < result[j].Code
		}
		if result[i].Target != result[j].Target {
			return result[i].Target < result[j].Target
		}
		return result[i].Resource.String() < result[j].Resource.String()
	})
	return result
}

func verifyProjectUninstallActions(contract projectcontract.Store, projectRoot string, actions []ProjectionAction) error {
	for _, action := range actions {
		if name, ok := projectcontract.NameOf(projectRoot, action.Target); ok {
			if action.Mode == ProjectionDeleteTarget {
				if file, err := contract.Stat(projectRoot, name); err != nil {
					return err
				} else if file.Exists {
					return fmt.Errorf("verify project removal %s: %w", action.ID, ErrVerificationFailed)
				}
			} else if err := verifyContractFile(contract, projectRoot, name, []byte(action.Content), fs.FileMode(action.FileMode)); err != nil {
				return err
			}
			continue
		}
		if action.Mode == ProjectionDeleteTarget {
			if _, err := os.Lstat(action.Target); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			return fmt.Errorf("verify project removal %s: %w", action.ID, ErrVerificationFailed)
		}
		if err := verifyProjectRegularFile(action.Target, []byte(action.Content), fs.FileMode(action.FileMode)); err != nil {
			return err
		}
	}
	return nil
}
