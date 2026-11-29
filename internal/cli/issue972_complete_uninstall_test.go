package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue972CompleteUninstallRemovesEverySurfaceOfASharedResource(t *testing.T) {
	pack := testsupport.SkillVariants("shared-surfaces")
	terminal := &fakeTerminal{interactive: true, approve: true}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	for _, surface := range []string{"agents", "claude"} {
		if out, err := executeCommand(t, NewRootCommand(opts), "install", pack.ID(), "--surface", surface); err != nil {
			t.Fatalf("install on %s: %v\n%s", surface, err, out)
		}
	}
	before := snapshotTree(t, project)

	out, err := executeCommand(t, NewRootCommand(opts), "uninstall", pack.ID(), "--dry-run")
	if err != nil {
		t.Fatalf("complete uninstall dry-run: %v\n%s", err, out)
	}
	for _, want := range []string{
		"COMPLETE PROJECT PACK UNINSTALL DRY-RUN",
		"Remove projection: skill:guide -> .agents/skills/guide",
		"Remove projection: skill:guide -> .claude/skills/guide",
		"Disposition: previewable",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("complete uninstall dry-run missing %q:\n%s", want, out)
		}
	}
	if snapshotTree(t, project) != before {
		t.Fatal("complete uninstall dry-run mutated the project")
	}

	terminal.calls = 0
	out, err = executeCommand(t, NewRootCommand(opts), "uninstall", pack.ID())
	if err != nil || !strings.Contains(out, "Verified project uninstall") {
		t.Fatalf("complete uninstall: %v\n%s", err, out)
	}
	if terminal.calls != 1 {
		t.Fatalf("complete uninstall approvals = %d, want 1", terminal.calls)
	}
	for _, target := range []string{".agents/skills/guide", ".claude/skills/guide", "packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
		if _, err := os.Lstat(filepath.Join(project, target)); !os.IsNotExist(err) {
			t.Fatalf("complete uninstall retained %s: %v", target, err)
		}
	}
}
