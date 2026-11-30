package localprojection

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/durablefs"
	"github.com/yersonargotev/packy/internal/skilltemplate"
)

type Executor struct {
	Host         string
	SymlinkKinds map[capabilitypack.ProjectionActionKind]bool
	FileKinds    map[capabilitypack.ProjectionActionKind]bool
	TreeKinds    map[capabilitypack.ProjectionActionKind]bool
}

// TreeFile is one inert regular file in a staged local projection tree.
type TreeFile struct {
	Path    string
	Content []byte
	Mode    fs.FileMode
}

// ExactTreeEntry is one path fact in an immutable local tree snapshot.
type ExactTreeEntry struct {
	Path          string
	Mode          fs.FileMode
	Directory     bool
	ContentSHA256 string
}

// ExactTreeSnapshot binds every relative directory and regular-file fact.
type ExactTreeSnapshot struct {
	Entries []ExactTreeEntry
	SHA256  string
}

// RenderSkillTemplate seals a rendered skill tree into the exact inert shape
// consumed by ProjectionAction and the local tree executor.
func RenderSkillTemplate(source, self string, names map[string]string, directoryMode fs.FileMode) ([]capabilitypack.ProjectionTreeFile, string, error) {
	rendered, err := skilltemplate.RenderTree(source, self, names)
	if err != nil {
		return nil, "", err
	}
	actionFiles := make([]capabilitypack.ProjectionTreeFile, len(rendered))
	treeFiles := make([]TreeFile, len(rendered))
	for i, file := range rendered {
		actionFiles[i] = capabilitypack.ProjectionTreeFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Mode: file.Mode}
		treeFiles[i] = TreeFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Mode: fs.FileMode(file.Mode)}
	}
	fingerprint, err := FingerprintTreeFiles(treeFiles, directoryMode)
	if err != nil {
		return nil, "", err
	}
	return actionFiles, fingerprint, nil
}

// Apply stages all supported local projections before committing them and
// restores already-committed targets if a later commit fails.
func (e Executor) Apply(actions []capabilitypack.ProjectionAction) error {
	changes := make([]FilesystemChange, 0, len(actions))
	targets := map[string]int{}
	for _, action := range actions {
		change := FilesystemChange{ID: action.ID, Target: action.Target, Delete: action.Mode == capabilitypack.ProjectionDeleteTarget, Settle: action.Mode == capabilitypack.ProjectionSettleTarget, errorVerb: "commit"}
		change.ExpectedTargetFingerprint = action.Precondition
		change.ExactTreeTarget = e.TreeKinds[action.Kind]
		if !change.Delete && !change.Settle {
			switch {
			case e.SymlinkKinds[action.Kind]:
				change.SymlinkSource = action.Source
			case e.TreeKinds[action.Kind]:
				change.FileMode = fs.FileMode(action.FileMode)
				var files []TreeFile
				if action.TreeFiles != nil {
					files = make([]TreeFile, len(action.TreeFiles))
					for i, file := range action.TreeFiles {
						files[i] = TreeFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Mode: fs.FileMode(file.Mode)}
					}
				} else {
					var err error
					files, err = exactTreeFiles(action.Source)
					if err != nil {
						return capabilitypack.ProjectionActionError{ID: action.ID, Err: fmt.Errorf("read copied tree: %w", err)}
					}
				}
				change.TreeFiles = files
				change.ExpectedTreeFingerprint = action.Version
			case e.FileKinds[action.Kind]:
				change.RegularFile = true
				change.FileContent = []byte(action.Content)
				change.FileMode = fs.FileMode(action.FileMode)
				if change.FileMode == 0 {
					change.FileMode = 0o600
				}
			default:
				return capabilitypack.ProjectionActionError{ID: action.ID, Err: fmt.Errorf("unsupported %s projection action %q", e.Host, action.Kind)}
			}
		}
		target := filepath.Clean(action.Target)
		if index, ok := targets[target]; ok {
			changes[index] = change
			continue
		}
		targets[target] = len(changes)
		changes = append(changes, change)
	}
	return ApplyFilesystemChanges(changes)
}

// exactTreeFiles converts an immutable source tree into the inert file payload
// required by ApplyFilesystemChanges. Its sealed fingerprint is carried by the
// action's Version field and verified before any target is published.
func exactTreeFiles(root string) ([]TreeFile, error) {
	files := make([]TreeFile, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("source tree contains non-regular path %s", path)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, TreeFile{Path: filepath.ToSlash(relative), Content: content, Mode: info.Mode().Perm()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// FingerprintCopiedTree returns the exact fingerprint a regular source tree
// will have after Packy materializes it with the selected directory mode.
func FingerprintCopiedTree(root string, directoryMode fs.FileMode) (string, error) {
	files, err := exactTreeFiles(root)
	if err != nil {
		return "", err
	}
	return FingerprintTreeFiles(files, directoryMode)
}

func FingerprintBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func FingerprintPath(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "missing", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "broken", true, nil
		}
		value, err := FingerprintTree(target)
		return value, true, err
	}
	if info.IsDir() {
		value, err := FingerprintTree(path)
		return value, true, err
	}
	data, err := os.ReadFile(path)
	return FingerprintBytes(data), true, err
}

func FingerprintTree(root string) (string, error) {
	var parts []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		parts = append(parts, filepath.ToSlash(rel)+"="+FingerprintBytes(data))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(parts)
	return FingerprintBytes([]byte(strings.Join(parts, "\n"))), nil
}

// FingerprintTreeFiles binds every relative path, file mode, and byte sequence
// before a composite tree reaches a host-visible path.
func FingerprintTreeFiles(files []TreeFile, directoryMode fs.FileMode) (string, error) {
	if directoryMode != 0o700 && directoryMode != 0o755 {
		return "", fmt.Errorf("invalid tree directory mode %04o", directoryMode)
	}
	normalized, err := normalizedTreeFiles(files)
	if err != nil {
		return "", err
	}
	entries := []ExactTreeEntry{{Path: ".", Mode: directoryMode, Directory: true}}
	directories := map[string]bool{".": true}
	for _, file := range normalized {
		for dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(file.Path))); dir != "."; dir = filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir))) {
			directories[dir] = true
		}
		entries = append(entries, ExactTreeEntry{Path: file.Path, Mode: file.Mode.Perm(), ContentSHA256: FingerprintBytes(file.Content)})
	}
	for path := range directories {
		if path != "." {
			entries = append(entries, ExactTreeEntry{Path: path, Mode: directoryMode, Directory: true})
		}
	}
	return fingerprintExactTreeEntries(entries), nil
}

// SnapshotExactTree rejects links and special files and binds every directory
// path/mode plus every regular-file path/mode/content digest.
func SnapshotExactTree(root string) (ExactTreeSnapshot, error) {
	var entries []ExactTreeEntry
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			entries = append(entries, ExactTreeEntry{Path: rel, Mode: info.Mode().Perm(), Directory: true})
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("composite tree contains non-regular path %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		entries = append(entries, ExactTreeEntry{Path: rel, Mode: info.Mode().Perm(), ContentSHA256: FingerprintBytes(data)})
		return nil
	})
	if err != nil {
		return ExactTreeSnapshot{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return ExactTreeSnapshot{Entries: entries, SHA256: fingerprintExactTreeEntries(entries)}, nil
}

// FingerprintExactTree returns the digest of an exact immutable tree snapshot.
func FingerprintExactTree(root string) (string, error) {
	snapshot, err := SnapshotExactTree(root)
	return snapshot.SHA256, err
}

// ObserveExactTree reports a target without following a terminal symlink. A
// changed path type is drift evidence, while malformed tree contents surface as
// an invalid fingerprint instead of escaping the adapter-owned root.
func ObserveExactTree(root string) (string, bool, error) {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return "missing", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "type:symlink", true, nil
	}
	if !info.IsDir() {
		return "type:" + info.Mode().Type().String(), true, nil
	}
	fingerprint, err := FingerprintExactTree(root)
	if err != nil {
		return "invalid:" + FingerprintBytes([]byte(err.Error())), true, nil
	}
	return fingerprint, true, nil
}

// ObserveSkillTarget uses the fingerprint contract of the target's current
// representation. This lets a lifecycle update prove ownership while moving a
// skill from a source link to a generated exact tree (or back).
func ObserveSkillTarget(root string) (string, bool, error) {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return "missing", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return ObserveExactTree(root)
	}
	return FingerprintPath(root)
}

// ChangedExactTreePaths derives the sorted concrete relative paths whose exact
// directory or regular-file facts differ between two snapshots.
func ChangedExactTreePaths(before, after ExactTreeSnapshot) []string {
	beforeFacts := exactTreeFactsByPath(before.Entries)
	afterFacts := exactTreeFactsByPath(after.Entries)
	paths := map[string]bool{}
	for path, fact := range beforeFacts {
		if afterFacts[path] != fact {
			paths[path] = true
		}
	}
	for path, fact := range afterFacts {
		if beforeFacts[path] != fact {
			paths[path] = true
		}
	}
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}
	sort.Strings(result)
	return result
}

func fingerprintExactTreeEntries(entries []ExactTreeEntry) string {
	facts := make([]string, len(entries))
	for i, entry := range entries {
		facts[i] = exactTreeEntryFact(entry)
	}
	sort.Strings(facts)
	return FingerprintBytes([]byte(strings.Join(facts, "\n")))
}

func exactTreeFactsByPath(entries []ExactTreeEntry) map[string]string {
	facts := make(map[string]string, len(entries))
	for _, entry := range entries {
		facts[entry.Path] = exactTreeEntryFact(entry)
	}
	return facts
}

func exactTreeEntryFact(entry ExactTreeEntry) string {
	kind := "file"
	if entry.Directory {
		kind = "directory"
	}
	return fmt.Sprintf("%s\x00%s\x00%04o\x00%s", entry.Path, kind, entry.Mode.Perm(), entry.ContentSHA256)
}

// TreeChange is one sealed tree replacement or deletion in a coherent local
// batch. Delete changes intentionally carry no files or fingerprint.
type TreeChange struct {
	ID                  string
	Target              string
	Files               []TreeFile
	ExpectedFingerprint string
	Delete              bool
}

// FilesystemChange is one neutral symlink or exact-tree replacement in a
// coherent host-local transaction.
type FilesystemChange struct {
	ID                        string
	Target                    string
	SymlinkSource             string
	TreeFiles                 []TreeFile
	ExpectedTreeFingerprint   string
	ExpectedTargetFingerprint string
	ExactTreeTarget           bool
	RegularFile               bool
	FileContent               []byte
	FileMode                  fs.FileMode
	Delete                    bool
	// Settle only recovers a batch an interruption left at Target.
	Settle    bool
	errorVerb string
}

type stagedFilesystemChange struct {
	change        FilesystemChange
	stage, backup string
	hadTarget     bool
	restored      bool
}

// ApplyFilesystemChanges stages and verifies every symlink and exact tree
// before publishing any target, then restores the complete batch if one commit
// boundary fails.
func ApplyFilesystemChanges(changes []FilesystemChange) (err error) {
	items := make([]stagedFilesystemChange, 0, len(changes))
	createdSet := map[string]bool{}
	var createdDirs []string
	succeeded := false
	defer func() {
		for _, item := range items {
			_ = durablefs.RemoveAll(item.stage)
			if succeeded {
				_ = durablefs.RemoveAll(item.backup)
			}
		}
		if !succeeded {
			for i := len(createdDirs) - 1; i >= 0; i-- {
				_ = os.Remove(createdDirs[i])
			}
		}
		var actionErr capabilitypack.ProjectionActionError
		if errors.As(err, &actionErr) {
			for _, item := range items {
				if item.restored {
					actionErr.RestoredFromInterruptedBatch = append(actionErr.RestoredFromInterruptedBatch, item.change.Target)
				}
			}
			err = actionErr
		}
	}()
	targets := map[string]bool{}
	for _, change := range changes {
		target := filepath.Clean(change.Target)
		if change.ID == "" || target == "." || targets[target] {
			return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("filesystem change requires unique identity and target")}
		}
		targets[target] = true
		tree := len(change.TreeFiles) > 0 || change.ExpectedTreeFingerprint != ""
		file := change.RegularFile
		if change.Settle {
			if change.Delete || tree || file || change.SymlinkSource != "" {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("filesystem settle must not contain a payload")}
			}
			stage, backup := StagePaths(target)
			if _, err := recoverInterruptedBatch(target, stage, backup); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("recover interrupted batch: %w", err)}
			}
			continue
		}
		if change.Delete {
			if tree || file || change.SymlinkSource != "" {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("filesystem deletion must not contain replacement payload")}
			}
		} else if boolCount(tree, file, change.SymlinkSource != "") != 1 {
			return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("filesystem change must contain exactly one symlink, regular-file, or tree payload")}
		}
		dirs, err := durablefs.MkdirAll(filepath.Dir(target), 0o700)
		if err != nil {
			return capabilitypack.ProjectionActionError{ID: change.ID, Err: err}
		}
		for _, dir := range dirs {
			if !createdSet[dir] {
				createdSet[dir] = true
				createdDirs = append(createdDirs, dir)
			}
		}
		stage, backup := StagePaths(target)
		item := stagedFilesystemChange{change: change, stage: stage, backup: backup}
		restored, err := recoverInterruptedBatch(target, stage, backup)
		if err != nil {
			return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("recover interrupted batch: %w", err)}
		}
		item.restored = restored
		item.change.Target = target
		if _, err := os.Lstat(target); err == nil {
			item.hadTarget = true
		} else if !os.IsNotExist(err) {
			return capabilitypack.ProjectionActionError{ID: change.ID, Err: err}
		}
		items = append(items, item)
		if change.Delete {
			continue
		} else if change.SymlinkSource != "" {
			if err := os.Symlink(change.SymlinkSource, stage); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("stage symlink: %w", err)}
			}
			if _, err := filepath.EvalSymlinks(stage); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("validate staged symlink: %w", err)}
			}
		} else if file {
			mode := change.FileMode
			if mode == 0 {
				mode = 0o600
			}
			if err := os.WriteFile(stage, change.FileContent, mode); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("stage: %w", err)}
			}
			staged, err := os.ReadFile(stage)
			if err != nil || string(staged) != string(change.FileContent) {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("validate staged: content mismatch")}
			}
			if err := durablefs.Sync(stage); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: fmt.Errorf("sync staged: %w", err)}
			}
		} else {
			normalized, err := normalizedTreeFiles(change.TreeFiles)
			if err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: err}
			}
			directoryMode := change.FileMode
			if directoryMode == 0 {
				directoryMode = 0o700
			}
			fingerprint, err := FingerprintTreeFiles(normalized, directoryMode)
			if err != nil || fingerprint != change.ExpectedTreeFingerprint {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: errors.New("tree payload does not match sealed fingerprint")}
			}
			if err := stageTree(stage, normalized, fingerprint, directoryMode); err != nil {
				return capabilitypack.ProjectionActionError{ID: change.ID, Err: err}
			}
		}
	}
	committed := 0
	for i := range items {
		item := &items[i]
		if item.change.ExpectedTargetFingerprint != "" {
			actual, err := filesystemChangeTargetFingerprint(item.change)
			if err == nil && actual != item.change.ExpectedTargetFingerprint {
				err = fmt.Errorf("target changed after preflight: expected %s, observed %s", item.change.ExpectedTargetFingerprint, actual)
				if item.restored {
					err = fmt.Errorf("target changed after preflight: restored the copy an interrupted batch left at %s; preview the change again", item.backup)
				}
			}
			if err != nil {
				if rollbackErr := rollbackFilesystemChanges(items[:committed]); rollbackErr != nil {
					err = fmt.Errorf("%w; rollback failed: %w", err, rollbackErr)
				}
				return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: err}
			}
		}
		verb := item.change.errorVerb
		if verb == "" {
			verb = "backup"
		}
		if item.hadTarget {
			if err := renameTreePath(item.change.Target, item.backup); err != nil {
				if rollbackErr := rollbackFilesystemChanges(items[:committed]); rollbackErr != nil {
					return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("%s: %v; rollback failed: %w", verb, err, rollbackErr)}
				}
				return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("%s: %w", verb, err)}
			}
		}
		if item.change.Delete {
			committed++
			continue
		}
		if err := renameTreePath(item.stage, item.change.Target); err != nil {
			if item.hadTarget {
				if restoreErr := renameTreePath(item.backup, item.change.Target); restoreErr != nil {
					if rollbackErr := rollbackFilesystemChanges(items[:committed]); rollbackErr != nil {
						return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("publish: %v; restore current target failed: %v; rollback failed: %w", err, restoreErr, rollbackErr)}
					}
					return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("publish: %v; restore current target failed: %w", err, restoreErr)}
				}
			}
			if rollbackErr := rollbackFilesystemChanges(items[:committed]); rollbackErr != nil {
				return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("publish: %v; rollback failed: %w", err, rollbackErr)}
			}
			return capabilitypack.ProjectionActionError{ID: item.change.ID, Err: fmt.Errorf("publish: %w", err)}
		}
		committed++
	}
	succeeded = true
	return nil
}

func StagePaths(target string) (stage, backup string) {
	target = filepath.Clean(target)
	stage = filepath.Join(filepath.Dir(target), ".packy-stage-"+FingerprintBytes([]byte(filepath.Base(target)))[:12])
	return stage, stage + ".backup"
}

func recoverInterruptedBatch(target, stage, backup string) (bool, error) {
	if err := durablefs.RemoveAll(stage); err != nil {
		return false, err
	}
	if _, err := os.Lstat(backup); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return true, renameTreePath(backup, target)
	} else if err != nil {
		return false, err
	}
	return false, durablefs.RemoveAll(backup)
}

func filesystemChangeTargetFingerprint(change FilesystemChange) (string, error) {
	info, err := os.Lstat(change.Target)
	if os.IsNotExist(err) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if change.ExactTreeTarget || len(change.TreeFiles) > 0 || change.ExpectedTreeFingerprint != "" {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			fingerprint, _, err := FingerprintPath(change.Target)
			return fingerprint, err
		}
		return FingerprintExactTree(change.Target)
	}
	fingerprint, _, err := FingerprintPath(change.Target)
	return fingerprint, err
}

func rollbackFilesystemChanges(items []stagedFilesystemChange) error {
	var errs []error
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if err := moveAside(item.change.Target, item.stage); err != nil {
			errs = append(errs, capabilitypack.ProjectionActionError{ID: item.change.ID, Err: err})
			continue
		}
		if item.hadTarget {
			if err := renameTreePath(item.backup, item.change.Target); err != nil {
				errs = append(errs, capabilitypack.ProjectionActionError{ID: item.change.ID, Err: err})
			}
		}
	}
	return errors.Join(errs...)
}

// moveAside renames a published target to its stage path, which batch cleanup
// and recovery remove, so a crash never leaves part of it beside its backup.
func moveAside(target, stage string) error {
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return renameTreePath(target, stage)
}

func boolCount(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}

var renameTreePath = durablefs.Rename

// ReplaceTrees stages and verifies every replacement before publishing any
// host-visible target, then rolls the complete batch back if a later commit
// fails.
func ReplaceTrees(changes []TreeChange) error {
	filesystemChanges := make([]FilesystemChange, 0, len(changes))
	for _, change := range changes {
		if change.ID == "" || change.Target == "" {
			return errors.New("composite tree change requires identity and target")
		}
		filesystemChanges = append(filesystemChanges, FilesystemChange{
			ID: change.ID, Target: change.Target, TreeFiles: change.Files,
			ExpectedTreeFingerprint: change.ExpectedFingerprint, Delete: change.Delete,
		})
	}
	return ApplyFilesystemChanges(filesystemChanges)
}

func ReplaceTree(target string, files []TreeFile, expectedFingerprint string) error {
	return ReplaceTrees([]TreeChange{{ID: target, Target: target, Files: files, ExpectedFingerprint: expectedFingerprint}})
}

func stageTree(stage string, files []TreeFile, expectedFingerprint string, directoryMode fs.FileMode) error {
	if err := os.Mkdir(stage, directoryMode); err != nil {
		return err
	}
	for _, file := range files {
		path := filepath.Join(stage, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(path), directoryMode); err != nil {
			return fmt.Errorf("stage composite tree: %w", err)
		}
		if err := os.WriteFile(path, file.Content, file.Mode.Perm()); err != nil {
			return fmt.Errorf("stage composite tree: %w", err)
		}
		if err := os.Chmod(path, file.Mode.Perm()); err != nil {
			return fmt.Errorf("stage composite tree mode: %w", err)
		}
	}
	if err := filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.Chmod(path, directoryMode)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("stage tree directory mode: %w", err)
	}
	fingerprint, err := FingerprintExactTree(stage)
	if err != nil {
		return fmt.Errorf("verify staged composite tree: %w", err)
	}
	if fingerprint != expectedFingerprint {
		return errors.New("staged composite tree fingerprint mismatch")
	}
	if err := durablefs.Sync(stage); err != nil {
		return fmt.Errorf("sync staged composite tree: %w", err)
	}
	return nil
}

func normalizedTreeFiles(files []TreeFile) ([]TreeFile, error) {
	if len(files) == 0 {
		return nil, errors.New("composite tree requires at least one file")
	}
	result := make([]TreeFile, len(files))
	seen := map[string]bool{}
	for i, file := range files {
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(file.Path)))
		if file.Path == "" || file.Path != clean || clean == "." || strings.HasPrefix(clean, "../") || filepath.IsAbs(filepath.FromSlash(file.Path)) || strings.Contains(file.Path, "\\") {
			return nil, fmt.Errorf("invalid composite tree path %q", file.Path)
		}
		if seen[file.Path] {
			return nil, fmt.Errorf("duplicate composite tree path %q", file.Path)
		}
		seen[file.Path] = true
		mode := file.Mode.Perm()
		if mode != 0o644 && mode != 0o755 {
			return nil, fmt.Errorf("invalid composite tree mode %04o for %q", mode, file.Path)
		}
		result[i] = TreeFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Mode: mode}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}
