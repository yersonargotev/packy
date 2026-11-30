package localprojection

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRollbackMovesThePublishedTargetAsideBeforeRestoringItsBackup(t *testing.T) {
	root := t.TempDir()
	first, second := filepath.Join(root, "skills", "first"), filepath.Join(root, "skills", "second")
	files, before := skillTree(t, "v1")
	if err := ReplaceTree(first, files, before); err != nil {
		t.Fatal(err)
	}
	stage, backup := StagePaths(first)
	original := renameTreePath
	t.Cleanup(func() { renameTreePath = original })
	movedAside := false
	renameTreePath = func(oldPath, newPath string) error {
		switch {
		case newPath == second:
			return errors.New("publish failed")
		case oldPath == first && newPath == stage:
			if err := original(oldPath, newPath); err != nil {
				return err
			}
			movedAside = true
			panic(errInterrupted)
		}
		return original(oldPath, newPath)
	}
	replacement, replacementFingerprint := skillTree(t, "v2")
	created, createdFingerprint := skillTree(t, "new")
	func() {
		defer func() {
			if recovered := recover(); recovered != nil && recovered != errInterrupted {
				panic(recovered)
			}
		}()
		_ = ReplaceTrees([]TreeChange{
			{ID: "skill:first", Target: first, Files: replacement, ExpectedFingerprint: replacementFingerprint},
			{ID: "skill:second", Target: second, Files: created, ExpectedFingerprint: createdFingerprint},
		})
	}()
	renameTreePath = original
	if !movedAside {
		t.Fatal("rollback did not move the published target aside before restoring its backup")
	}
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		t.Fatalf("target after an interrupted rollback: %v, want missing", err)
	}
	if got, err := FingerprintExactTree(backup); err != nil || got != before {
		t.Fatalf("backup = %q, want the intact copy %q: %v", got, before, err)
	}

	if err := ApplyFilesystemChanges([]FilesystemChange{{ID: "skill:first", Target: first, ExactTreeTarget: true, TreeFiles: files, ExpectedTreeFingerprint: before, ExpectedTargetFingerprint: before}}); err != nil {
		t.Fatalf("next batch after an interrupted rollback: %v", err)
	}
	if got, err := FingerprintExactTree(first); err != nil || got != before {
		t.Fatalf("target = %q, want the restored backup %q: %v", got, before, err)
	}
	assertOnlyEntry(t, filepath.Dir(first), "first")
}
