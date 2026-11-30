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
	"strings"

	"github.com/yersonargotev/packy/internal/failurecode"
)

const ProjectUninstallPreviewSchemaVersion = 3

type ProjectUninstallRequest struct {
	PackID      string
	Surface     Surface
	ProjectRoot string
	Force       bool
}

type ProjectUninstallScope string

const (
	ProjectUninstallSurface ProjectUninstallScope = "surface"
	ProjectUninstallPack    ProjectUninstallScope = "pack"
)

type JSONProjectUninstallPreview struct {
	SchemaVersion  int                       `json:"schema_version"`
	Report         string                    `json:"report"`
	DryRun         bool                      `json:"dry_run"`
	ProjectRoot    string                    `json:"project_root"`
	Pack           ProjectManifestPack       `json:"pack"`
	Surface        Surface                   `json:"surface,omitempty"`
	Scope          ProjectUninstallScope     `json:"scope"`
	Force          bool                      `json:"force"`
	Projections    []ProjectProjectionStatus `json:"projections"`
	ForcedRemovals []ProjectProjectionStatus `json:"forced_removals"`
	Contracts      []string                  `json:"contracts"`
	Blockers       []ProjectInstallBlocker   `json:"blockers"`
	Disposition    ProjectInstallDisposition `json:"disposition"`
	Observation    string                    `json:"observation"`
	projectRoot    string
	request        ProjectUninstallRequest
	actions        []ProjectionAction
}

type ProjectUninstallApplyRequest struct {
	Preview   JSONProjectUninstallPreview
	PackyHome string
	Adapters  map[Surface]SurfaceAdapter
}

type ProjectUninstallApplyResult struct {
	SchemaVersion int    `json:"schema_version"`
	Report        string `json:"report"`
	Status        string `json:"status"`
	Observation   string `json:"observation"`
	// Projections counts the projections whose removal this Apply verified. It
	// is human-output evidence, not part of the JSON report.
	Projections int `json:"-"`
}

type ProjectUninstallNotActionableError struct{ Disposition ProjectInstallDisposition }

func (e ProjectUninstallNotActionableError) Error() string {
	return fmt.Sprintf("project uninstall preview is not actionable: %s", e.Disposition)
}

func (ProjectUninstallNotActionableError) FailureCode() failurecode.Code {
	return failurecode.PlanBlocked
}

func PreviewProjectUninstall(ctx context.Context, request ProjectUninstallRequest, adapters map[Surface]SurfaceAdapter) (JSONProjectUninstallPreview, error) {
	report := JSONProjectUninstallPreview{
		SchemaVersion: ProjectUninstallPreviewSchemaVersion, Report: "project-uninstall-preview", DryRun: true,
		ProjectRoot: "<project-root>", projectRoot: request.ProjectRoot, request: request,
		Contracts: []string{"PACKY-NOTICES.md", "packy.json", "packy.lock.json"}, Blockers: []ProjectInstallBlocker{},
		Force: request.Force, ForcedRemovals: []ProjectProjectionStatus{},
	}
	if request.Surface != "" {
		if err := ValidateSurface(request.Surface); err != nil {
			return report, err
		}
	}
	if request.ProjectRoot == "" || request.PackID == "" || len(adapters) == 0 {
		return report, errors.New("project uninstall preview requires the project root, pack, and adapters")
	}
	installation, err := LoadProjectInstallation(request.ProjectRoot)
	if failurecode.Of(err) == failurecode.NotInstalled {
		lockMissing, lockErr := projectPathMissing(filepath.Join(request.ProjectRoot, "packy.lock.json"))
		if lockErr != nil {
			return report, lockErr
		}
		if lockMissing {
			return convergedProjectUninstall(report), nil
		}
	}
	if err != nil {
		return report, err
	}
	pack, installed := findProjectManifestPack(installation.Manifest.Packs, request.PackID)
	if !installed {
		return convergedProjectUninstall(report), nil
	}
	report.Pack = pack
	surfaces := pack.Surfaces
	if request.Surface == "" {
		report.Scope = ProjectUninstallPack
	} else {
		if !projectSupportsSurface(pack.Surfaces, request.Surface) {
			return report, failurecode.Error{Code: failurecode.NotInstalled, Message: fmt.Sprintf("capability pack %q is not installed on CLI surface %q", request.PackID, request.Surface)}
		}
		report.Scope, report.Surface = ProjectUninstallSurface, request.Surface
		surfaces = []Surface{request.Surface}
	}
	// A resource shared by several surfaces has one projection per surface, so
	// each surface needs its own observation.
	scopedInstallation := projectInstallationForPack(installation, pack.ID)
	retainedLock := installation.Lock
	requirementSatisfied := true
	type surfaceProjection struct {
		surface    Surface
		projection ObservedProjection
	}
	var observed []surfaceProjection
	for _, surface := range surfaces {
		adapter := adapters[surface]
		if adapter == nil {
			return report, fmt.Errorf("project uninstall preview requires an adapter for CLI surface %q", surface)
		}
		status, err := InspectProjectStatus(ctx, ProjectStatusRequest{
			ProjectRoot: request.ProjectRoot, PackID: pack.ID, Surface: surface, RequireInstalled: true,
			Adapters: map[Surface]SurfaceAdapter{surface: adapter},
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
			if blocker.Code == "host_discovery_conflict" || blocker.Code == "project_drift" && blocker.Resource != (ResourceIdentity{}) {
				continue
			}
			report.Blockers = append(report.Blockers, blocker)
		}
		requirementSatisfied = requirementSatisfied && status.Packs[0].RequirementSatisfied
		observation, err := inspectSurface(ctx, adapter, SurfaceTransition{
			ProjectRoot: request.ProjectRoot, ProjectInstallation: &scopedInstallation, ProjectGoal: ProjectionAbsent,
		})
		if err != nil {
			return report, err
		}
		uninstallStatuses, err := projectProjectionStatusesFromObservation(request.ProjectRoot, scopedInstallation.Lock, observation, surface, pack.ID, ProjectInspectionScopeWorkstation)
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
	projectionKey := func(surface Surface, resource, target string) string {
		return string(surface) + "\x00" + resource + "\x00" + target
	}
	statuses := make(map[string]ProjectProjectionStatus, len(report.Projections))
	for _, projection := range report.Projections {
		statuses[projectionKey(projection.Surface, projection.Resource.String(), projection.Target)] = projection
	}
	forcedUninstall := "packy uninstall " + pack.ID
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
			repair := projectTargetRepair(request.ProjectRoot, projected.Target, projectRepairCommand(pack.ID, projected.Surface))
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
			report.Blockers = append(report.Blockers, projectUninstallDriftBlocker(projection, projectTargetRepair(request.ProjectRoot, projection.Target, projectRepairCommand(pack.ID, projection.Surface))))
		}
	}
	actions, err = coalesceProjectRemovalActions(actions)
	if err != nil {
		return report, err
	}
	manifestPath := filepath.Join(request.ProjectRoot, "packy.json")
	lockPath := filepath.Join(request.ProjectRoot, "packy.lock.json")
	if report.Scope == ProjectUninstallSurface && len(removeProjectSurface(pack.Surfaces, request.Surface)) > 0 {
		pack = withoutProjectSurfaceIntent(pack, request.Surface)
		noticeAction, noticeBlockers, noticeErr := planProjectNoticeRemoval(request.ProjectRoot, pack, request.Surface, installation.Lock)
		if noticeErr != nil {
			return report, noticeErr
		}
		report.Blockers = append(report.Blockers, noticeBlockers...)
		if len(noticeBlockers) == 0 {
			actions = append(actions, noticeAction)
		}
		retainedLock.Receipts = removeProjectReceipt(retainedLock.Receipts, pack.ID, request.Surface)
		retainedLock, err = hydrateProjectLock(retainedLock)
		if err != nil {
			return report, err
		}
		retainedLock = filterProjectLockMetadataToReceipts(retainedLock)
		report.Pack = pack
		manifest := installation.Manifest
		manifest.Packs = replaceProjectManifestPack(manifest.Packs, pack)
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
			ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Content: string(manifestData), FileMode: 0o644, Precondition: projectTargetFingerprint(manifestPath), Description: "remove the selected project surface intent"},
			ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Content: string(lockData), FileMode: 0o644, Precondition: projectTargetFingerprint(lockPath), Description: "publish the remaining project receipts"},
		)
	} else {
		noticeAction, noticeBlockers, noticeErr := planProjectNoticeRemoval(request.ProjectRoot, pack, request.Surface, installation.Lock)
		if noticeErr != nil {
			return report, noticeErr
		}
		report.Blockers = append(report.Blockers, noticeBlockers...)
		if len(noticeBlockers) == 0 {
			actions = append(actions, noticeAction)
		}
		if len(installation.Manifest.Packs) > 1 {
			manifest := installation.Manifest
			manifest.Packs = removeProjectManifestPack(manifest.Packs, pack.ID)
			manifestData, marshalErr := marshalProjectManifest(manifest)
			if marshalErr != nil {
				return report, marshalErr
			}
			remainingLock, retainErr := projectLockWithoutPack(installation.Lock, pack.ID)
			if retainErr != nil {
				return report, retainErr
			}
			remainingLock.ManifestSHA256 = fingerprintProjectBytes(manifestData)
			lockData, marshalErr := marshalProjectLock(remainingLock)
			if marshalErr != nil {
				return report, marshalErr
			}
			actions = append(actions,
				ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Content: string(manifestData), FileMode: 0o644, Precondition: projectTargetFingerprint(manifestPath), Description: "remove one direct Pack from the project manifest"},
				ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Content: string(lockData), FileMode: 0o644, Precondition: projectTargetFingerprint(lockPath), Description: "publish the remaining independent Pack receipts"},
			)
		} else {
			actions = append(actions,
				ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Mode: ProjectionDeleteTarget, Precondition: projectTargetFingerprint(manifestPath), Description: "remove the project pack manifest"},
				ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Mode: ProjectionDeleteTarget, Precondition: projectTargetFingerprint(lockPath), Description: "remove the project pack lock after all owned projections verify absent"},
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

// convergedProjectUninstall reports an undeclared Pack with empty projections and
// contracts, keeping the requested surface as the scope.
func convergedProjectUninstall(report JSONProjectUninstallPreview) JSONProjectUninstallPreview {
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

func removeProjectReceipt(receipts []installedPackReceipt, packID string, surface Surface) []installedPackReceipt {
	result := make([]installedPackReceipt, 0, len(receipts)-1)
	for _, receipt := range receipts {
		if receipt.Pack.ID != packID || receipt.Surface != surface {
			result = append(result, receipt)
		}
	}
	return result
}

func filterProjectLockMetadataToReceipts(lock ProjectLockProposal) ProjectLockProposal {
	owns := func(resource ResourceIdentity, surface Surface) bool {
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
	bindings := make([]LifecycleBinding, 0, len(lock.Bindings))
	for _, binding := range lock.Bindings {
		if owns(ResourceIdentity{Kind: binding.Kind, ID: binding.ID}, binding.Surface) {
			bindings = append(bindings, binding)
		}
	}
	lock.Bindings = bindings
	degradations := make([]LifecycleExclusion, 0, len(lock.Degradations))
	for _, degradation := range lock.Degradations {
		resource, err := ParseResourceIdentity(degradation.ID)
		if degradation.ResourceKind == "" || err == nil && owns(resource, degradation.Surface) {
			degradations = append(degradations, degradation)
		}
	}
	lock.Degradations = degradations
	sensitive := make([]ProjectSensitiveDisclosure, 0, len(lock.Sensitive))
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
	receipts := make([]installedPackReceipt, 0, len(lock.Receipts))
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

func removeProjectSurface(surfaces []Surface, removed Surface) []Surface {
	result := make([]Surface, 0, len(surfaces))
	for _, surface := range surfaces {
		if surface != removed {
			result = append(result, surface)
		}
	}
	return sortedProjectSurfaces(result)
}

func withoutProjectSurface(projections []ProjectProjectionPlan, surface Surface) []ProjectProjectionPlan {
	result := make([]ProjectProjectionPlan, 0, len(projections))
	for _, projection := range projections {
		if projection.Surface == surface {
			continue
		}
		result = append(result, projection)
	}
	return result
}

func ApplyProjectUninstall(ctx context.Context, request ProjectUninstallApplyRequest) (ProjectUninstallApplyResult, error) {
	preview := request.Preview
	if len(request.Adapters) == 0 || request.PackyHome == "" || preview.projectRoot == "" {
		return ProjectUninstallApplyResult{}, errors.New("project uninstall Apply requires the exact preview, adapters, and Packy Home")
	}
	if preview.Disposition != ProjectInstallPreviewable {
		return ProjectUninstallApplyResult{}, ProjectUninstallNotActionableError{Disposition: preview.Disposition}
	}
	guard, err := acquireProjectInstallGuard(ctx, preview.projectRoot)
	if err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	defer guard.Close()
	if err := CheckInterruptedProjectApply(request.PackyHome, preview.projectRoot); err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	fresh, err := PreviewProjectUninstall(ctx, preview.request, request.Adapters)
	if err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	if fresh.Observation != preview.Observation {
		return ProjectUninstallApplyResult{}, StalePlanError{Precondition: "project targets changed after preview"}
	}
	if fresh.Disposition != ProjectInstallPreviewable {
		return ProjectUninstallApplyResult{}, ProjectUninstallNotActionableError{Disposition: fresh.Disposition}
	}
	// Contract actions carry no surface; the adapter set routes them to contractWriter.
	contractWriter := fresh.request.Surface
	if contractWriter == "" {
		contractWriter = fresh.Pack.Surfaces[0]
	}
	adapter := NewProjectSurfaceAdapterSet(request.Adapters, contractWriter)
	lockIndex := -1
	for i, action := range fresh.actions {
		if action.Kind == ActionProjectLockFile {
			lockIndex = i
			break
		}
	}
	if lockIndex < 0 {
		return ProjectUninstallApplyResult{}, errors.New("project uninstall plan omitted the final lock removal")
	}
	nonLock := append([]ProjectionAction(nil), fresh.actions[:lockIndex]...)
	lockAction := fresh.actions[lockIndex]
	forward := append(append([]ProjectionAction(nil), nonLock...), lockAction)
	rollback, err := captureMutationRollback(forward)
	if err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	if err := rollback.plan(forward, lockAction.Target); err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	if err := beginProjectApplyJournal(request.PackyHome, fresh.projectRoot, "uninstall", fresh.Pack.ID, rollback); err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	fail := func(cause error) (ProjectUninstallApplyResult, error) {
		return ProjectUninstallApplyResult{}, rollbackProjectMutation(ctx, adapter, rollback, cause)
	}
	if actionErr := rollback.apply(ctx, adapter, nonLock); actionErr != nil {
		return fail(actionErr)
	}
	if err := verifyProjectUninstallActions(nonLock); err != nil {
		return fail(err)
	}
	if actionErr := rollback.apply(ctx, adapter, []ProjectionAction{lockAction}); actionErr != nil {
		return fail(actionErr)
	}
	if lockAction.Mode == ProjectionDeleteTarget {
		if missing, err := projectPathMissing(lockAction.Target); err != nil || !missing {
			if err == nil {
				err = ErrVerificationFailed
			}
			return fail(err)
		}
	} else if err := verifyProjectRegularFile(lockAction.Target, []byte(lockAction.Content), fs.FileMode(lockAction.FileMode)); err != nil {
		return fail(err)
	}
	if err := removeProjectApplyJournal(rollback.journal); err != nil {
		return ProjectUninstallApplyResult{}, err
	}
	removeEmptyProjectionParents(fresh.projectRoot, fresh.actions)
	return ProjectUninstallApplyResult{SchemaVersion: 2, Report: "project-uninstall-apply", Status: "verified", Observation: fresh.Observation, Projections: len(fresh.Projections)}, nil
}

// removeEmptyProjectionParents removes each real directory between a deleted
// target and the project root that the deletion left empty. os.Remove refuses
// a non-empty directory, so other content and its parents stay.
func removeEmptyProjectionParents(projectRoot string, actions []ProjectionAction) {
	root := filepath.Clean(projectRoot)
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

func planProjectNoticeRemoval(projectRoot string, pack ProjectManifestPack, surface Surface, lock ProjectLockProposal) (ProjectionAction, []ProjectInstallBlocker, error) {
	path := filepath.Join(projectRoot, "PACKY-NOTICES.md")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution is missing", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
		}
		return ProjectionAction{}, nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ProjectionAction{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the project notices target or mode differs from the lock", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
	}
	surfaces := []Surface{surface}
	if surface == "" {
		surfaces = append([]Surface(nil), pack.Surfaces...)
	}
	remaining := string(data)
	for _, target := range surfaces {
		start, end := projectNoticeMarkers(pack.ID, target)
		fragment, found := extractProjectContribution(remaining, start, end)
		lockedNotice, receiptFound := projectNoticeReceiptProjection(lock.Receipts, pack.ID, target)
		if !found || !receiptFound || fingerprintProjectBytes([]byte(fragment)) != lockedNotice.Digest || strings.Count(remaining, start) != 1 || strings.Count(remaining, end) != 1 {
			return ProjectionAction{}, []ProjectInstallBlocker{{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution differs from the lock", Remediation: "restore the exact locked notice contribution before uninstalling"}}, nil
		}
		remaining = strings.Replace(remaining, fragment, "", 1)
	}
	action := ProjectionAction{ID: "project-contract:notices", Kind: ActionProjectNoticesFile, Target: path, Content: remaining, FileMode: uint32(info.Mode().Perm()), Precondition: fingerprintProjectBytes(data), Description: "remove the exact project Packy notice contribution"}
	if strings.TrimSpace(remaining) == "" {
		action.Content, action.Mode = "", ProjectionDeleteTarget
	}
	return action, nil, nil
}

func sealProjectUninstallPreview(report JSONProjectUninstallPreview) string {
	report.Observation = ""
	data, _ := json.Marshal(struct {
		Report  JSONProjectUninstallPreview
		Actions []ProjectionAction
	}{Report: report, Actions: report.actions})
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

func verifyProjectUninstallActions(actions []ProjectionAction) error {
	for _, action := range actions {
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
