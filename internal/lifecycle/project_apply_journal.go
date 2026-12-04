package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/durablefs"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

const projectApplyJournalSchemaVersion = 1

// projectApplyJournal is the durable form of the mutationRollback of one
// project Apply. Publishing or removing CommitTarget commits the Apply.
type projectApplyJournal struct {
	SchemaVersion int                   `json:"schema_version"`
	Operation     string                `json:"operation"`
	PackID        string                `json:"pack_id"`
	CommitTarget  string                `json:"commit_target,omitempty"`
	Images        []projectJournalImage `json:"images"`
}

// projectJournalImage is one rollbackImage: the restore action of a
// project-relative target with its fingerprints before and after the Apply.
type projectJournalImage struct {
	ID       string               `json:"id"`
	Surface  pack.Surface         `json:"surface,omitempty"`
	Target   string               `json:"target"`
	Kind     ProjectionActionKind `json:"kind"`
	FileMode uint32               `json:"file_mode,omitempty"`
	Content  []byte               `json:"content,omitempty"`
	Link     string               `json:"link,omitempty"`
	Tree     []projectJournalFile `json:"tree,omitempty"`
	Before   string               `json:"before"`
	Written  string               `json:"written"`
}

type projectJournalFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Mode    uint32 `json:"mode"`
}

const ProjectApplyInterruptedRemediation = "run a project install, update, or uninstall to restore it"

// ProjectApplyInterruptedError reports a project Apply that stopped before it
// committed or rolled back. The next install, update, or uninstall in the
// project that is not a dry run recovers it.
type ProjectApplyInterruptedError struct {
	Operation, PackID, Journal string
}

func (e ProjectApplyInterruptedError) Error() string {
	return fmt.Sprintf("project installation is interrupted: the %s of %s did not finish; %s (journal %s)", e.Operation, e.PackID, ProjectApplyInterruptedRemediation, e.Journal)
}

func (e ProjectApplyInterruptedError) FailureCode() failurecode.Code {
	return failurecode.ProjectApplyInterrupted
}

// ProjectRecoveryConflictError reports journaled targets that changed after
// the interruption. Recovery kept the journal and changed no target beyond
// settling the batches the interruption left.
type ProjectRecoveryConflictError struct {
	Operation, PackID, Journal string
	Paths                      []string
}

func (e ProjectRecoveryConflictError) Error() string {
	return fmt.Sprintf("cannot restore the interrupted %s of %s: %s changed after the interruption; make each path match its content before or after that Apply, then run a project install, update, or uninstall again (journal %s)", e.Operation, e.PackID, strings.Join(e.Paths, ", "), e.Journal)
}

func (e ProjectRecoveryConflictError) FailureCode() failurecode.Code {
	return failurecode.ProjectRecoveryConflict
}

type ProjectRecoveryRequest struct {
	ProjectRoot string
	PackyHome   string
	Adapter     SurfaceAdapter
	Contract    projectcontract.Store
}

// ProjectRecovery names the interrupted Apply a recovery finished. It is zero
// when no Apply was pending.
type ProjectRecovery struct {
	Operation string
	PackID    string
	Committed bool
}

// RecoverProjectApply rolls back the interrupted project Apply of the project
// under its guard, or removes the journal of one that had committed.
func RecoverProjectApply(ctx context.Context, request ProjectRecoveryRequest) (ProjectRecovery, error) {
	if request.ProjectRoot == "" || request.PackyHome == "" || request.Adapter == nil || request.Contract == nil {
		return ProjectRecovery{}, errors.New("project Apply recovery requires the project root, Packy Home, adapter, and contract store")
	}
	guard, err := acquireProjectInstallGuard(ctx, request.ProjectRoot)
	if err != nil {
		return ProjectRecovery{}, err
	}
	defer guard.Close()
	path, err := projectApplyJournalPath(request.PackyHome, request.ProjectRoot)
	if err != nil {
		return ProjectRecovery{}, err
	}
	journal, pending, err := loadProjectApplyJournal(path)
	if err != nil || !pending {
		return ProjectRecovery{}, err
	}
	recovery := ProjectRecovery{Operation: journal.Operation, PackID: journal.PackID}
	interrupted := ProjectApplyInterruptedError{Operation: journal.Operation, PackID: journal.PackID, Journal: path}
	rollback, err := journal.rollback(request.ProjectRoot, request.Contract)
	if err != nil {
		return ProjectRecovery{}, fmt.Errorf("%w: %w", interrupted, err)
	}
	if err := rollback.settle(ctx, request.Adapter); err != nil {
		return ProjectRecovery{}, fmt.Errorf("%w: %w", interrupted, err)
	}
	if rollback.committed() {
		recovery.Committed = true
		return recovery, removeProjectApplyJournal(path)
	}
	if conflicts := rollback.conflicts(); len(conflicts) > 0 {
		paths := make([]string, len(conflicts))
		for i, target := range conflicts {
			if paths[i], err = journalTarget(request.ProjectRoot, target); err != nil {
				return ProjectRecovery{}, err
			}
		}
		return ProjectRecovery{}, ProjectRecoveryConflictError{Operation: journal.Operation, PackID: journal.PackID, Journal: path, Paths: paths}
	}
	if err := rollback.restore(ctx, request.Adapter); err != nil {
		return ProjectRecovery{}, fmt.Errorf("%w: %w", interrupted, err)
	}
	return recovery, removeProjectApplyJournal(path)
}

// CheckInterruptedProjectApply reports a pending project Apply journal without
// changing anything. A journal whose project guard another process holds
// belongs to a live Apply, so it reports nothing then.
func CheckInterruptedProjectApply(packyHome, projectRoot string) error {
	guard, held, err := tryProjectInstallGuard(projectRoot)
	if err != nil || held {
		return err
	}
	defer guard.Close()
	return checkPendingProjectApply(packyHome, projectRoot)
}

// checkPendingProjectApply reports a pending journal. Its caller holds the
// project guard.
func checkPendingProjectApply(packyHome, projectRoot string) error {
	path, err := projectApplyJournalPath(packyHome, projectRoot)
	if err != nil {
		return err
	}
	journal, pending, err := loadProjectApplyJournal(path)
	if err != nil || !pending {
		return err
	}
	return ProjectApplyInterruptedError{Operation: journal.Operation, PackID: journal.PackID, Journal: path}
}

func projectApplyJournalPath(packyHome, projectRoot string) (string, error) {
	directory, err := projectActivationDirectory(packyHome, projectRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, "apply-journal", "journal.json"), nil
}

func loadProjectApplyJournal(path string) (projectApplyJournal, bool, error) {
	var journal projectApplyJournal
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return journal, false, nil
	}
	if err != nil {
		return journal, false, err
	}
	if err := pack.StrictDecode(data, &journal); err != nil || journal.SchemaVersion != projectApplyJournalSchemaVersion {
		if err == nil {
			err = fmt.Errorf("unsupported schema version %d", journal.SchemaVersion)
		}
		return journal, true, failurecode.Wrap(failurecode.ProjectApplyInterrupted, fmt.Errorf("project installation is interrupted, but its journal %s is unreadable: %w", path, err))
	}
	return journal, true, nil
}

// beginProjectApplyJournal makes the planned rollback of an Apply durable.
// Call it after plan and before the Apply's first project write.
func beginProjectApplyJournal(packyHome, projectRoot, operation, packID string, rollback *mutationRollback) error {
	path, err := projectApplyJournalPath(packyHome, projectRoot)
	if err != nil {
		return err
	}
	journal := projectApplyJournal{SchemaVersion: projectApplyJournalSchemaVersion, Operation: operation, PackID: packID, Images: make([]projectJournalImage, 0, len(rollback.images))}
	if rollback.commit != "" {
		if journal.CommitTarget, err = journalTarget(projectRoot, rollback.commit); err != nil {
			return err
		}
	}
	for _, image := range rollback.images {
		restore := image.restore
		target, err := journalTarget(projectRoot, restore.Target)
		if err != nil {
			return err
		}
		entry := projectJournalImage{ID: restore.ID, Surface: restore.Surface, Target: target, Kind: restore.Kind, FileMode: restore.FileMode, Link: restore.Source, Before: image.before, Written: image.planned}
		if restore.Kind == ActionRestoreFile {
			entry.Content = []byte(restore.Content)
		}
		for _, file := range restore.TreeFiles {
			entry.Tree = append(entry.Tree, projectJournalFile{Path: file.Path, Content: file.Content, Mode: file.Mode})
		}
		journal.Images = append(journal.Images, entry)
	}
	data, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if _, err := durablefs.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := durablefs.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	rollback.journal = path
	return nil
}

func removeProjectApplyJournal(path string) error {
	if path == "" {
		return nil
	}
	return durablefs.RemoveAll(filepath.Dir(path))
}

func journalTarget(projectRoot, target string) (string, error) {
	relative, err := RelativeProjectTarget(projectRoot, target)
	return filepath.ToSlash(relative), err
}

// rollback rebuilds the mutationRollback the journal made durable. Every
// target must stay a safe path inside the project.
func (j projectApplyJournal) rollback(projectRoot string, contract projectcontract.Store) (*mutationRollback, error) {
	rollback := &mutationRollback{project: projectRoot, contract: contract}
	seen := map[string]bool{}
	for _, entry := range j.Images {
		if !safeProjectContractTarget(entry.Target) || seen[entry.Target] {
			return nil, fmt.Errorf("journal target %q is unsafe or repeated", entry.Target)
		}
		seen[entry.Target] = true
		target := filepath.Join(projectRoot, filepath.FromSlash(entry.Target))
		if err := validateProjectTargetPath(projectRoot, target); err != nil {
			return nil, err
		}
		restore := ProjectionAction{ID: entry.ID, Surface: entry.Surface, Kind: entry.Kind, Target: target, FileMode: entry.FileMode, Description: "restore " + target}
		switch {
		case entry.Before == "missing":
			restore.Kind, restore.Mode = ActionRestoreTree, ProjectionDeleteTarget
		case entry.Kind == ActionRestoreFile:
			restore.Content = string(entry.Content)
		case entry.Kind == ActionRestoreLink:
			restore.Source = entry.Link
		case entry.Kind == ActionRestoreTree:
			restore.Version = entry.Before
			restore.TreeFiles = make([]ProjectionTreeFile, len(entry.Tree))
			for i, file := range entry.Tree {
				restore.TreeFiles[i] = ProjectionTreeFile{Path: file.Path, Content: file.Content, Mode: file.Mode}
			}
		default:
			return nil, fmt.Errorf("journal target %q has unsupported kind %q", entry.Target, entry.Kind)
		}
		rollback.images = append(rollback.images, rollbackImage{restore: restore, before: entry.Before, written: entry.Written, planned: entry.Written})
	}
	if j.CommitTarget != "" {
		if !seen[j.CommitTarget] {
			return nil, fmt.Errorf("journal commit target %q is not journaled", j.CommitTarget)
		}
		rollback.commit = filepath.Join(projectRoot, filepath.FromSlash(j.CommitTarget))
	}
	return rollback, nil
}
