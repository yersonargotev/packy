package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/localprojection"
)

func copyTestTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(to, relative), 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, relative), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func appendTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(readFileString(t, path)+text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newIssue991Project(t *testing.T, surface string) (issue973Project, string, string) {
	t.Helper()
	p := newIssue973Project(t, testsupport.CapabilityRich("residue-"+surface), "--surface", surface, "--resource", "skill:helper")
	helper := filepath.Join(p.project, "."+surface, "skills", "helper")
	_, backup := localprojection.StagePaths(helper)
	return p, helper, backup
}

func TestIssue991ProjectCommandsIgnoreAndRemoveAStaleInterruptedBackup(t *testing.T) {
	for _, surface := range []string{"claude", "agents"} {
		t.Run(surface, func(t *testing.T) {
			p, helper, backup := newIssue991Project(t, surface)
			copyTestTree(t, helper, backup)
			appendTestFile(t, filepath.Join(backup, "SKILL.md"), "Content the interrupted batch replaced.\n")

			if out, err := p.run(t, "install", p.packID, "--surface", surface, "--resource", "skill:helper", "--dry-run"); err != nil {
				t.Fatalf("install preview with a stale interrupted backup: %v\n%s", err, out)
			}
			if !issue973Exists(t, backup) {
				t.Fatal("preview removed the interrupted batch backup")
			}
			appendTestFile(t, filepath.Join(helper, "SKILL.md"), "Local drift.\n")
			if out, err := p.update(t, surface, "--force", "--yes"); err != nil {
				t.Fatalf("forced update with a stale interrupted backup: %v\n%s", err, out)
			}
			if issue973Exists(t, backup) {
				t.Fatal("stale interrupted batch backup remains after the update")
			}
			p.verify(t)
		})
	}
}

func TestIssue991ProjectUpdateRestoresTheOnlyCopyAnInterruptedBatchLeft(t *testing.T) {
	for _, surface := range []string{"claude", "agents"} {
		t.Run(surface, func(t *testing.T) {
			p, helper, backup := newIssue991Project(t, surface)
			skill := filepath.Join(helper, "SKILL.md")
			appendTestFile(t, skill, "Local drift.\n")
			drifted := readFileString(t, skill)
			if err := os.Rename(helper, backup); err != nil {
				t.Fatal(err)
			}

			out, err := p.update(t, surface, "--force", "--yes")
			if err == nil || !strings.Contains(err.Error(), "interrupted batch") {
				t.Fatalf("update planned against the missing target: %v, want a refusal naming the interrupted batch\n%s", err, out)
			}
			if got := readFileString(t, skill); got != drifted {
				t.Fatalf("restored skill = %q, want the only copy %q", got, drifted)
			}
			if out, err := p.update(t, surface, "--force", "--yes"); err != nil {
				t.Fatalf("update of the restored target: %v\n%s", err, out)
			}
			if issue973Exists(t, backup) {
				t.Fatal("interrupted batch backup remains after the update")
			}
			p.verify(t)
		})
	}
}

func TestIssue991GlobalUpdateKeepsTheOnlyCopyAnInterruptedBatchLeft(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	skill := filepath.Join(helper, "SKILL.md")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")
	appendTestFile(t, skill, "Local drift.\n")
	drifted := readFileString(t, skill)
	_, backup := localprojection.StagePaths(helper)
	if err := os.Rename(helper, backup); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "update", alpha.ID(), "--surface", "agents")
	if err == nil || !strings.Contains(err.Error(), "interrupted batch") {
		t.Fatalf("update planned against the missing target: %v, want a refusal naming the interrupted batch\n%s", err, out)
	}
	if got := readFileString(t, skill); got != drifted {
		t.Fatalf("restored skill = %q, want the only copy %q", got, drifted)
	}
	issue990RequireOnlyEntries(t, filepath.Dir(helper), "helper")
}
