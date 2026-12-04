package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// ProjectApply is one Apply in a project. It holds the project guard from
// BeginProjectApply until Close, and journals its writes (ADR 0051) so an
// interrupted Apply is rolled back before the next one.
type ProjectApply struct {
	guard     *projectInstallGuard
	packyHome string
	adapter   SurfaceAdapter
	rollback  *mutationRollback
}

// BeginProjectApply takes the guard of the project of plan for an Apply
// through adapter. It refuses while an interrupted Apply of the project awaits
// recovery.
func BeginProjectApply(ctx context.Context, packyHome string, plan ProjectInstallPlan, adapter SurfaceAdapter) (*ProjectApply, error) {
	if adapter == nil || plan.projectRoot == "" || packyHome == "" {
		return nil, errors.New("project installation Apply requires the exact preview, adapter, and Packy Home")
	}
	return beginProjectApply(ctx, packyHome, plan.projectRoot, adapter)
}

func beginProjectApply(ctx context.Context, packyHome, projectRoot string, adapter SurfaceAdapter) (*ProjectApply, error) {
	guard, err := acquireProjectInstallGuard(ctx, projectRoot)
	if err != nil {
		return nil, err
	}
	if err := checkPendingProjectApply(packyHome, projectRoot); err != nil {
		guard.Close()
		return nil, err
	}
	return &ProjectApply{guard: guard, packyHome: packyHome, adapter: adapter}, nil
}

// Close releases the project guard.
func (a *ProjectApply) Close() error { return a.guard.Close() }

// WriteInstall journals and writes the projections, the manifest, the notices,
// and last the lock of plan, verifying each before the lock commits it. A
// failed write or verification restores the project.
func (a *ProjectApply) WriteInstall(ctx context.Context, contract projectcontract.Store, plan ProjectInstallPlan, observedAt time.Time) error {
	adapter := a.adapter
	manifest, err := marshalProjectManifest(plan.Manifest)
	if err != nil {
		return err
	}
	lock, err := marshalProjectLock(plan.Lock)
	if err != nil {
		return err
	}
	nonLock := make([]ProjectionAction, 0, len(plan.actions)+2)
	for _, action := range plan.actions {
		if _, relErr := RelativeProjectTarget(plan.projectRoot, action.Target); relErr != nil {
			return relErr
		}
		nonLock = append(nonLock, action)
	}
	manifestPath := filepath.Join(plan.projectRoot, string(projectcontract.Manifest))
	if matches, matchErr := contractFileMatches(contract, plan.projectRoot, projectcontract.Manifest, manifest, 0o644); matchErr != nil {
		return matchErr
	} else if !matches {
		nonLock = append(nonLock, ProjectionAction{ID: "project-contract:manifest", Kind: ActionProjectManifestFile, Target: manifestPath, Content: string(manifest), FileMode: 0o644, Precondition: contractFingerprint(contract, plan.projectRoot, projectcontract.Manifest), Description: "write the project pack manifest"})
	}
	if !plan.noticeIntact {
		nonLock = append(nonLock, ProjectionAction{ID: "project-contract:notices", Kind: ActionProjectNoticesFile, Target: filepath.Join(plan.projectRoot, string(projectcontract.Notices)), Content: plan.noticeContent, FileMode: plan.noticeMode, Precondition: plan.noticeBefore, Description: "merge the project Packy notice contribution"})
	}
	sort.SliceStable(nonLock, func(i, j int) bool { return nonLock[i].Target < nonLock[j].Target })
	lockPath := filepath.Join(plan.projectRoot, string(projectcontract.Lock))
	lockAction := ProjectionAction{ID: "project-contract:lock", Kind: ActionProjectLockFile, Target: lockPath, Content: string(lock), FileMode: 0o644, Precondition: contractFingerprint(contract, plan.projectRoot, projectcontract.Lock), Description: "publish the verified project pack lock"}
	lockMatches, err := contractFileMatches(contract, plan.projectRoot, projectcontract.Lock, lock, 0o644)
	if err != nil {
		return err
	}
	writeLock := !lockMatches

	forward := append([]ProjectionAction(nil), nonLock...)
	if writeLock {
		forward = append(forward, lockAction)
	}
	rollback, err := captureMutationRollback(plan.projectRoot, contract, forward)
	if err != nil {
		return err
	}
	commit, operation := "", "install"
	if writeLock {
		commit = lockPath
	}
	if plan.updateRequest.PackID != "" {
		operation = "update"
	}
	if err := rollback.plan(forward, commit); err != nil {
		return err
	}
	if err := beginProjectApplyJournal(a.packyHome, plan.projectRoot, operation, plan.Pack.ID, rollback); err != nil {
		return err
	}
	a.rollback = rollback
	if actionErr := rollback.apply(ctx, adapter, nonLock); actionErr != nil {
		return a.Restore(ctx, actionErr)
	}
	if err := verifyProjectInstallSurface(ctx, adapter, plan, observedAt); err != nil {
		return a.Restore(ctx, err)
	}
	if err := verifyContractFile(contract, plan.projectRoot, projectcontract.Manifest, manifest, 0o644); err != nil {
		return a.Restore(ctx, err)
	}
	if err := verifyProjectNoticeContribution(contract, plan); err != nil {
		return a.Restore(ctx, err)
	}
	if writeLock {
		if actionErr := rollback.apply(ctx, adapter, []ProjectionAction{lockAction}); actionErr != nil {
			return a.Restore(ctx, actionErr)
		}
	}
	return nil
}

// Restore rolls back what WriteInstall or WriteUninstall wrote and reports
// cause as a ProjectMutationError whose rollback was verified.
func (a *ProjectApply) Restore(ctx context.Context, cause error) error {
	return rollbackProjectMutation(ctx, a.adapter, a.rollback, cause)
}

// Commit removes the journal of the verified Apply.
func (a *ProjectApply) Commit() error {
	return removeProjectApplyJournal(a.rollback.journal)
}

func rollbackProjectMutation(ctx context.Context, adapter SurfaceAdapter, rollback *mutationRollback, cause error) error {
	if err := rollback.restore(ctx, adapter); err != nil {
		return fmt.Errorf("project mutation failed (%v) and rollback failed: %w", cause, err)
	}
	if err := removeProjectApplyJournal(rollback.journal); err != nil {
		return fmt.Errorf("project mutation failed (%v) and its verified rollback kept the journal: %w", cause, err)
	}
	return ProjectMutationError{Cause: cause, RollbackVerified: true}
}

// ProjectMutationError reports a failed project mutation whose rollback was
// independently verified by the project lifecycle owner.
type ProjectMutationError struct {
	Cause            error
	RollbackVerified bool
}

func (e ProjectMutationError) Error() string { return e.Cause.Error() }
func (e ProjectMutationError) Unwrap() error { return e.Cause }

func marshalProjectManifest(proposal ProjectContractProposal) ([]byte, error) {
	packs := make([]projectManifestPackDocument, 0, len(proposal.Packs))
	for _, pack := range proposal.Packs {
		packs = append(packs, projectManifestPackDocument{ID: pack.ID, SurfaceIntents: append([]ProjectSurfaceIntent(nil), pack.SurfaceIntents...)})
	}
	value := projectManifestDocument{SchemaVersion: proposal.SchemaVersion, Packs: packs}
	data, err := json.MarshalIndent(value, "", "  ")
	return append(data, '\n'), err
}

func fingerprintProjectBytes(data []byte) string {
	return projectcontract.Fingerprint(data, nil)
}

func marshalProjectLock(proposal ProjectLockProposal) ([]byte, error) {
	data, err := json.MarshalIndent(proposal, "", "  ")
	return append(data, '\n'), err
}

func renderProjectNoticeBlock(preview ProjectInstallPlan) string {
	var out strings.Builder
	start, end := projectcontract.NoticeMarkers(preview.Pack.ID, string(preview.Surface))
	fmt.Fprintf(&out, "%s\n", start)
	out.WriteString("## Packy project notices\n\n")
	fmt.Fprintf(&out, "Pack: %s %s\n\nSurface: %s\n\nReviewed Pack content is authoritative.\n\n", preview.Pack.ID, preview.Pack.Version, preview.Surface)
	if len(preview.Notices.Contributions) == 0 {
		out.WriteString("No additional downstream notice text is required by the reviewed Pack contract.\n")
	}
	for _, notice := range preview.Notices.Contributions {
		fmt.Fprintf(&out, "## %s\n\nLicense: %s\n\n%s\n\n", notice.Resource, notice.License, notice.Attribution)
		if notice.text != "" {
			out.WriteString(notice.text)
			out.WriteString("\n\n")
		}
	}
	out.WriteString(end)
	return out.String()
}

func planProjectNotices(contract projectcontract.Store, preview ProjectInstallPlan, lockExists, allowMissingRestore bool, priorNoticeSHA256 string) (string, uint32, string, bool, []ProjectInstallBlocker, error) {
	current, err := contract.Read(preview.projectRoot, projectcontract.Notices)
	before, mode := "missing", uint32(0o644)
	if err == nil {
		info, statErr := contract.Stat(preview.projectRoot, projectcontract.Notices)
		if statErr != nil {
			return "", 0, "", false, nil, statErr
		}
		if !info.Regular {
			return "", 0, "", false, []ProjectInstallBlocker{{Code: "unsafe_path", Target: preview.Notices.Path, Detail: "project notices target is not a regular file", Remediation: "move or remove the unsafe target before installation"}}, nil
		}
		before, mode = fingerprintProjectBytes(current), uint32(info.Mode)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", 0, "", false, nil, err
	}
	content := string(current)
	start, end := projectcontract.NoticeMarkers(preview.Pack.ID, string(preview.Surface))
	starts, ends := strings.Count(content, start), strings.Count(content, end)
	block := renderProjectNoticeBlock(preview)
	if starts == 0 && ends == 0 {
		if lockExists && !allowMissingRestore {
			return content, mode, before, false, []ProjectInstallBlocker{{Code: "owned_drift", Target: preview.Notices.Path, Detail: "the locked Packy notice contribution is missing", Remediation: "restore the generated notice contribution before installation"}}, nil
		}
		return projectcontract.MergeNotice(content, block, start, end), mode, before, false, nil, nil
	}
	if starts != 1 || ends != 1 {
		return content, mode, before, false, []ProjectInstallBlocker{{Code: "ambiguous_packy_markers", Target: preview.Notices.Path, Detail: "the project notices contain malformed or duplicate Packy markers", Remediation: "restore one exact Packy notice contribution before installation"}}, nil
	}
	fragment, found := projectcontract.ExtractNotice(content, start, end)
	if !found {
		return content, mode, before, false, []ProjectInstallBlocker{{Code: "ambiguous_packy_markers", Target: preview.Notices.Path, Detail: "the project notices contain malformed Packy markers", Remediation: "restore one exact Packy notice contribution before installation"}}, nil
	}
	if fragment != block {
		if allowMissingRestore && priorNoticeSHA256 != "" && fingerprintProjectBytes([]byte(fragment)) == priorNoticeSHA256 {
			return projectcontract.MergeNotice(content, block, start, end), mode, before, false, nil, nil
		}
		code := "ambiguous_packy_markers"
		if lockExists {
			code = "owned_drift"
		}
		return content, mode, before, false, []ProjectInstallBlocker{{Code: code, Target: preview.Notices.Path, Detail: "the Packy notice contribution differs from the admitted content", Remediation: "restore the exact generated notice contribution before installation"}}, nil
	}
	return content, mode, before, true, nil, nil
}

func verifyProjectNoticeContribution(contract projectcontract.Store, preview ProjectInstallPlan) error {
	lockedNotice, found := projectNoticeReceiptProjection(preview.Lock.Receipts, preview.Pack.ID, preview.Surface)
	if !found {
		return fmt.Errorf("verify project notice contribution: %w", ErrVerificationFailed)
	}
	_, _, _, intact, blockers, err := planProjectNotices(contract, preview, true, false, lockedNotice.Digest)
	if err != nil || !intact || len(blockers) > 0 {
		return fmt.Errorf("verify project notice contribution: %w", ErrVerificationFailed)
	}
	return nil
}

func readExistingProjectLock(contract projectcontract.Store, projectRoot string) (ProjectLockProposal, bool, error) {
	info, err := contract.Stat(projectRoot, projectcontract.Lock)
	if err != nil {
		return ProjectLockProposal{}, false, err
	}
	if !info.Exists {
		return ProjectLockProposal{}, false, nil
	}
	if !info.Regular {
		return ProjectLockProposal{}, false, errors.New("project lock is not a regular file")
	}
	data, err := contract.Read(projectRoot, projectcontract.Lock)
	if err != nil {
		return ProjectLockProposal{}, false, err
	}
	var lock ProjectLockProposal
	if err := pack.StrictDecode(data, &lock); err != nil {
		return ProjectLockProposal{}, false, fmt.Errorf("decode project lock: %w", err)
	}
	if lock.SchemaVersion < projectLockSchemaVersion {
		return ProjectLockProposal{}, false, earlierProjectLockError{schemaVersion: lock.SchemaVersion}
	}
	if !supportedProjectLockVersion(lock) {
		return ProjectLockProposal{}, false, errors.New("project lock schema or minimum Packy capability is unsupported")
	}
	for i, receipt := range lock.Receipts {
		if !receipt.Pack.CatalogRef.Paired() {
			return ProjectLockProposal{}, false, fmt.Errorf("project lock receipt for capability pack %q has an incomplete catalog reference", receipt.Pack.ID)
		}
		ref, err := receipt.Pack.CatalogRef.Canonical()
		if err != nil {
			return ProjectLockProposal{}, false, fmt.Errorf("project lock receipt for capability pack %q: %w", receipt.Pack.ID, err)
		}
		lock.Receipts[i].Pack.CatalogRef = ref
	}
	lock, err = hydrateProjectLock(lock)
	if err != nil {
		return ProjectLockProposal{}, false, err
	}
	return lock, true, nil
}

type earlierProjectLockError struct{ schemaVersion int }

func (e earlierProjectLockError) Error() string {
	return fmt.Sprintf("project lock at schema_version %d does not name the catalog of each Pack; follow %s to reinstall the project Packs", e.schemaVersion, pack.CatalogAdoptionGuide)
}

func supportedProjectLockVersion(lock ProjectLockProposal) bool {
	return lock.SchemaVersion == projectLockSchemaVersion && lock.MinimumPackyCapability == ""
}

func findProjectSurfaceLockProjection(lock ProjectLockProposal, surface pack.Surface, resource pack.ResourceIdentity, target string) (ProjectProjectionPlan, bool) {
	for _, projection := range lock.Projections {
		if projection.Surface == surface && projection.Resource == resource && filepath.Clean(projection.Target) == filepath.Clean(target) && projection.OwnerPack != "" {
			return projection, true
		}
	}
	return ProjectProjectionPlan{}, false
}

func findProjectLockProjection(lock ProjectLockProposal, resource pack.ResourceIdentity, target string) (ProjectProjectionPlan, bool) {
	for _, projection := range lock.Projections {
		if projection.Resource == resource && filepath.Clean(projection.Target) == filepath.Clean(target) && projection.OwnerPack != "" && projection.Surface != "" {
			return projection, true
		}
	}
	return ProjectProjectionPlan{}, false
}

func inspectProjectContract(contract projectcontract.Store, preview ProjectInstallPlan, existingLock ProjectLockProposal, lockExists, allowRefresh bool) (bool, []ProjectInstallBlocker, error) {
	manifest, err := marshalProjectManifest(preview.Manifest)
	if err != nil {
		return false, nil, err
	}
	lock, err := marshalProjectLock(preview.Lock)
	if err != nil {
		return false, nil, err
	}
	targets := []struct {
		name    projectcontract.Name
		content []byte
	}{{projectcontract.Manifest, manifest}, {projectcontract.Lock, lock}}
	if !lockExists {
		var blockers []ProjectInstallBlocker
		for _, target := range targets {
			file, err := contract.Stat(preview.projectRoot, target.name)
			if err != nil {
				return false, nil, err
			}
			if file.Exists {
				blockers = append(blockers, ProjectInstallBlocker{Code: "foreign_contract_target", Target: string(target.name), Detail: "project contract target exists without a valid Packy lock", Remediation: "move or remove the foreign target before installation"})
			}
		}
		return false, blockers, nil
	}
	refreshNeeded := !projectLocksEqual(existingLock, preview.Lock)
	if refreshNeeded && !allowRefresh {
		return false, []ProjectInstallBlocker{{Code: "owned_drift", Target: preview.Lock.Path, Detail: "the project lock does not match the exact admitted installation intent", Remediation: "restore the generated project lock before installation"}}, nil
	}
	var blockers []ProjectInstallBlocker
	for _, target := range targets {
		file, err := contract.Stat(preview.projectRoot, target.name)
		if err != nil || !file.Regular {
			blockers = append(blockers, ProjectInstallBlocker{Code: "owned_drift", Target: string(target.name), Detail: "a locked project contract target is missing or unsafe", Remediation: "restore the generated project contract before installation"})
			continue
		}
		data, err := contract.Read(preview.projectRoot, target.name)
		if err != nil {
			return false, nil, err
		}
		if string(data) != string(target.content) {
			if !allowRefresh {
				blockers = append(blockers, ProjectInstallBlocker{Code: "owned_drift", Target: string(target.name), Detail: "a locked project contract target has changed", Remediation: "restore the generated project contract before installation"})
			} else {
				refreshNeeded = true
			}
		}
		if file.Mode != 0o644 {
			blockers = append(blockers, ProjectInstallBlocker{Code: "owned_drift", Target: string(target.name), Detail: "a locked project contract target has an unexpected mode", Remediation: "restore the generated project contract mode before installation"})
		}
	}
	if len(blockers) > 0 {
		return false, blockers, nil
	}
	if refreshNeeded {
		return false, nil, nil
	}
	if !preview.noticeIntact {
		return false, nil, nil
	}
	for _, projection := range preview.Projections {
		if projection.ObservedState != "owned" {
			return false, nil, nil
		}
	}
	return true, nil, nil
}

// contractFingerprint is the precondition of a write to one contract file.
func contractFingerprint(contract projectcontract.Store, projectRoot string, name projectcontract.Name) string {
	return projectcontract.Fingerprint(contract.Read(projectRoot, name))
}

func contractFileMatches(contract projectcontract.Store, projectRoot string, name projectcontract.Name, expected []byte, mode fs.FileMode) (bool, error) {
	file, err := contract.Stat(projectRoot, name)
	if err != nil || !file.Exists {
		return false, err
	}
	if !file.Regular {
		return false, fmt.Errorf("project contract target %s is not a regular file", filepath.Join(projectRoot, string(name)))
	}
	data, err := contract.Read(projectRoot, name)
	if err != nil {
		return false, err
	}
	return string(data) == string(expected) && file.Mode == mode.Perm(), nil
}

func verifyContractFile(contract projectcontract.Store, projectRoot string, name projectcontract.Name, expected []byte, mode fs.FileMode) error {
	file, err := contract.Stat(projectRoot, name)
	if err != nil || !file.Regular || file.Mode != mode.Perm() {
		return fmt.Errorf("verify project contract %s: %w", name, ErrVerificationFailed)
	}
	data, err := contract.Read(projectRoot, name)
	if err != nil || string(data) != string(expected) {
		return fmt.Errorf("verify project contract %s: %w", name, ErrVerificationFailed)
	}
	return nil
}

func verifyProjectRegularFile(path string, expected []byte, mode fs.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode.Perm() {
		return fmt.Errorf("verify project contract %s: %w", filepath.Base(path), ErrVerificationFailed)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(expected) {
		return fmt.Errorf("verify project contract %s: %w", filepath.Base(path), ErrVerificationFailed)
	}
	return nil
}

func projectLocksEqual(left, right ProjectLockProposal) bool {
	leftData, _ := json.Marshal(left)
	rightData, _ := json.Marshal(right)
	return string(leftData) == string(rightData)
}

func verifyProjectInstallSurface(ctx context.Context, adapter SurfaceAdapter, preview ProjectInstallPlan, observedAt time.Time) error {
	observation, err := inspectSurface(ctx, adapter, SurfaceTransition{Desired: preview.pack, ProjectRoot: preview.projectRoot, ObservedAt: observedAt})
	if err != nil {
		return err
	}
	return verifyProjectProjectionObservation(preview.projectRoot, preview.Projections, observation)
}

func verifyProjectProjectionObservation(projectRoot string, expected []ProjectProjectionPlan, observation SurfaceInspection) error {
	want := make(map[string]string, len(expected))
	for _, projection := range expected {
		want[projection.Resource.String()+"\x00"+filepath.Clean(filepath.FromSlash(projection.Target))] = projection.DesiredFingerprint
	}
	for _, projection := range observation.Projections {
		relative, relativeErr := RelativeProjectTarget(projectRoot, projection.Action.Target)
		if relativeErr != nil {
			return relativeErr
		}
		key := projection.ID + "\x00" + filepath.Clean(filepath.FromSlash(relative))
		desired, ok := want[key]
		if ok && (!projection.Exists || normalizeProjectProjectionFingerprint(projection.ObservedFingerprint) != desired) {
			return fmt.Errorf("verify project projection %s (exists=%t observed=%s desired=%s): %w", projection.ID, projection.Exists, normalizeProjectProjectionFingerprint(projection.ObservedFingerprint), desired, ErrVerificationFailed)
		}
		delete(want, key)
	}
	if len(want) > 0 {
		return fmt.Errorf("verify project projections: %w", ErrVerificationFailed)
	}
	return nil
}

type projectInstallGuard struct{ file *os.File }

func acquireProjectInstallGuard(ctx context.Context, root string) (*projectInstallGuard, error) {
	file, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	for {
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return &projectInstallGuard{file: file}, nil
		} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func tryProjectInstallGuard(root string) (*projectInstallGuard, bool, error) {
	file, err := os.Open(root)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return &projectInstallGuard{file: file}, false, nil
}

func (guard *projectInstallGuard) Close() error {
	if guard == nil || guard.file == nil {
		return nil
	}
	file := guard.file
	guard.file = nil
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return file.Close()
}
