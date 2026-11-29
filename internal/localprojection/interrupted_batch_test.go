package localprojection

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
)

func skillTree(t *testing.T, content string) ([]TreeFile, string) {
	t.Helper()
	files := []TreeFile{{Path: "SKILL.md", Content: []byte(content), Mode: 0o644}}
	fingerprint, err := FingerprintTreeFiles(files, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	return files, fingerprint
}

var errInterrupted = errors.New("interrupted")

func interruptPublication(t *testing.T, target string, published bool, run func() error) {
	t.Helper()
	original := renameTreePath
	renameTreePath = func(oldPath, newPath string) error {
		if newPath == target && !strings.HasSuffix(oldPath, ".backup") {
			if published {
				if err := original(oldPath, newPath); err != nil {
					return err
				}
			}
			panic(errInterrupted)
		}
		return original(oldPath, newPath)
	}
	defer func() {
		renameTreePath = original
		if recovered := recover(); recovered != errInterrupted {
			t.Fatalf("batch was not interrupted: %v", recovered)
		}
	}()
	_ = run()
}

func assertOnlyEntry(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != name {
			t.Errorf("residue %s remains beside the target", entry.Name())
		}
	}
}

func TestBatchRemovesTheStaleBackupAnInterruptedBatchLeftForItsTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "skills", "helper")
	files, fingerprint := skillTree(t, "v1")
	if err := ReplaceTree(target, files, fingerprint); err != nil {
		t.Fatal(err)
	}
	files, fingerprint = skillTree(t, "v2")
	interruptPublication(t, target, true, func() error { return ReplaceTree(target, files, fingerprint) })

	files, fingerprint = skillTree(t, "v3")
	if err := ReplaceTrees([]TreeChange{{ID: "skill:helper", Target: target, Files: files, ExpectedFingerprint: fingerprint}}); err != nil {
		t.Fatalf("replacement after an interrupted batch: %v", err)
	}
	if got, err := FingerprintExactTree(target); err != nil || got != fingerprint {
		t.Fatalf("target = %q, want %q: %v", got, fingerprint, err)
	}
	assertOnlyEntry(t, filepath.Dir(target), "helper")
}

func TestBatchRestoresTheOnlyCopyAnInterruptedBatchLeftInItsBackup(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "skills", "helper")
	files, fingerprint := skillTree(t, "v1")
	if err := ReplaceTree(target, files, fingerprint); err != nil {
		t.Fatal(err)
	}
	original, err := FingerprintExactTree(target)
	if err != nil {
		t.Fatal(err)
	}
	files, fingerprint = skillTree(t, "v2")
	interruptPublication(t, target, false, func() error { return ReplaceTree(target, files, fingerprint) })
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("interrupted batch left the target in place: %v", err)
	}

	files, fingerprint = skillTree(t, "v3")
	change := FilesystemChange{ID: "skill:helper", Target: target, TreeFiles: files, ExpectedTreeFingerprint: fingerprint, ExpectedTargetFingerprint: "missing"}
	err = ApplyFilesystemChanges([]FilesystemChange{change})
	var actionErr capabilitypack.ProjectionActionError
	if !errors.As(err, &actionErr) || !strings.Contains(err.Error(), "interrupted batch") || !slices.Equal(actionErr.RestoredFromInterruptedBatch, []string{target}) {
		t.Fatalf("error = %#v, want a refusal that reports %s as recovered", err, target)
	}
	if got, err := FingerprintExactTree(target); err != nil || got != original {
		t.Fatalf("target after the stale batch = %q, want the restored %q: %v", got, original, err)
	}

	change.ExpectedTargetFingerprint = original
	if err := ApplyFilesystemChanges([]FilesystemChange{change}); err != nil {
		t.Fatalf("replacement of the restored target: %v", err)
	}
	if got, err := FingerprintExactTree(target); err != nil || got != fingerprint {
		t.Fatalf("target = %q, want %q: %v", got, fingerprint, err)
	}
	assertOnlyEntry(t, filepath.Dir(target), "helper")
}

func TestReplaceTreesRestoresEveryTargetWhenOneRestoreFails(t *testing.T) {
	root := t.TempDir()
	targets := []string{filepath.Join(root, "skills", "one"), filepath.Join(root, "skills", "two"), filepath.Join(root, "skills", "three")}
	changes := make([]TreeChange, len(targets))
	for i, target := range targets {
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		files, fingerprint := skillTree(t, "new")
		changes[i] = TreeChange{ID: "skill:" + filepath.Base(target), Target: target, Files: files, ExpectedFingerprint: fingerprint}
	}

	originalRename := renameTreePath
	t.Cleanup(func() { renameTreePath = originalRename })
	renameTreePath = func(oldPath, newPath string) error {
		if newPath == targets[2] && !strings.HasSuffix(oldPath, ".backup") {
			return errors.New("injected third publication failure")
		}
		if newPath == targets[1] && strings.HasSuffix(oldPath, ".backup") {
			return errors.New("injected second restore failure")
		}
		return originalRename(oldPath, newPath)
	}
	err := ReplaceTrees(changes)
	if err == nil || !strings.Contains(err.Error(), "injected second restore failure") || !strings.Contains(err.Error(), "skill:two") {
		t.Fatalf("error = %v, want the failed restore of skill:two", err)
	}
	for _, target := range []string{targets[0], targets[2]} {
		if data, readErr := os.ReadFile(filepath.Join(target, "SKILL.md")); readErr != nil || string(data) != "old" {
			t.Errorf("%s after rollback = %q, want old: %v", filepath.Base(target), data, readErr)
		}
	}
	entries, readErr := os.ReadDir(filepath.Dir(targets[0]))
	if readErr != nil {
		t.Fatal(readErr)
	}
	backups := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".backup") {
			backups++
		}
	}
	if backups != 1 {
		t.Fatalf("backups after rollback = %d, want only the unrestored skill:two backup", backups)
	}
}
