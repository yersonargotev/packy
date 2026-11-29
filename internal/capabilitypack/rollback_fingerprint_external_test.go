package capabilitypack_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/localprojection"
)

func TestRollbackPreconditionMatchesTheLocalProjectionCheck(t *testing.T) {
	fixtures := map[string]func(t *testing.T, root, target string){
		"file": func(t *testing.T, root, target string) {
			writeFixtureFile(t, target, "instructions\n", 0o640)
		},
		"tree": func(t *testing.T, root, target string) {
			writeFixtureTree(t, target)
		},
		"empty directory": func(t *testing.T, root, target string) {
			mkdirFixture(t, target, 0o700)
		},
		"link to tree": func(t *testing.T, root, target string) {
			source := filepath.Join(root, "source")
			writeFixtureTree(t, source)
			linkFixture(t, source, target)
		},
		"link to file": func(t *testing.T, root, target string) {
			source := filepath.Join(root, "source.md")
			writeFixtureFile(t, source, "linked\n", 0o600)
			linkFixture(t, source, target)
		},
		"broken link": func(t *testing.T, root, target string) {
			linkFixture(t, filepath.Join(root, "missing"), target)
		},
	}
	executor := localprojection.Executor{
		Host:         "test",
		SymlinkKinds: map[capabilitypack.ProjectionActionKind]bool{capabilitypack.ActionRestoreLink: true},
		TreeKinds:    map[capabilitypack.ProjectionActionKind]bool{capabilitypack.ActionRestoreTree: true},
		FileKinds:    map[capabilitypack.ProjectionActionKind]bool{capabilitypack.ActionRestoreFile: true},
	}
	for name, build := range fixtures {
		for _, kind := range []capabilitypack.ProjectionActionKind{capabilitypack.ActionRestoreTree, capabilitypack.ActionRestoreFile, capabilitypack.ActionRestoreLink} {
			t.Run(name+"/"+string(kind), func(t *testing.T) {
				root := t.TempDir()
				target := filepath.Join(root, "target")
				build(t, root, target)
				action := capabilitypack.ProjectionAction{ID: "restore:target", Kind: kind, Target: target, Mode: capabilitypack.ProjectionDeleteTarget}
				precondition, err := capabilitypack.RollbackFingerprint(action)
				if err != nil {
					t.Fatal(err)
				}
				action.Precondition = precondition
				if err := executor.Apply([]capabilitypack.ProjectionAction{action}); err != nil {
					t.Fatalf("local projection rejected the rollback precondition %s: %v", precondition, err)
				}
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Fatalf("target after the guarded delete: %v", err)
				}
			})
		}
	}
}

func writeFixtureTree(t *testing.T, root string) {
	t.Helper()
	mkdirFixture(t, root, 0o750)
	writeFixtureFile(t, filepath.Join(root, "SKILL.md"), "skill\n", 0o644)
	mkdirFixture(t, filepath.Join(root, "references", "deep"), 0o700)
	writeFixtureFile(t, filepath.Join(root, "references", "deep", "notes.md"), "notes\n", 0o600)
	writeFixtureFile(t, filepath.Join(root, "references", "run.sh"), "#!/bin/sh\n", 0o755)
	mkdirFixture(t, filepath.Join(root, "empty"), 0o755)
}

func mkdirFixture(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func writeFixtureFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func linkFixture(t *testing.T, source, target string) {
	t.Helper()
	if err := os.Symlink(source, target); err != nil {
		t.Fatal(err)
	}
}
