package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

func issue1021Project(t *testing.T, pack testsupport.Fixture) (app.Options, string) {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	return fixture.options, project
}

func assertApprovalsPrintedOnce(t *testing.T, out string) {
	t.Helper()
	approvals := 0
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "Approve ") {
			continue
		}
		approvals++
		if !strings.HasSuffix(line, "? yes (--yes)") {
			t.Fatalf("approval question %q printed apart from its --yes answer:\n%s", line, out)
		}
	}
	if approvals == 0 {
		t.Fatalf("no approval line:\n%s", out)
	}
}

func TestIssue1021YesPrintsEachProjectApprovalOnce(t *testing.T) {
	fixture := testsupport.CapabilityRich("issue1021-approvals")
	opts, project := issue1021Project(t, fixture)
	run := func(args ...string) string {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	assertApprovalsPrintedOnce(t, run("install", fixture.ID(), "--surface", "claude", "--resource", "skill:helper", "--yes"))
	installation, err := lifecycle.LoadProjectInstallation(projectcontract.Files{}, project)
	if err != nil {
		t.Fatal(err)
	}
	installation.Lock.Receipts[0].Sensitive = []receipt.ProjectSensitiveDisclosure{{
		Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceClaude,
		Resource: pack.ResourceIdentity{Kind: "skill", ID: "helper"}, Detail: "host-owned-runtime-consent",
	}}
	lock, err := json.MarshalIndent(installation.Lock, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), append(lock, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	assertApprovalsPrintedOnce(t, run("activate", fixture.ID(), "--surface", "claude", "--project", "--yes"))
	deactivation := run("deactivate", fixture.ID(), "--surface", "claude", "--project", "--yes")
	assertApprovalsPrintedOnce(t, deactivation)
	issue1082RequireLine(t, deactivation, "Personal project deactivation preview")
	run("activate", fixture.ID(), "--surface", "claude", "--project", "--yes")
	assertApprovalsPrintedOnce(t, run("uninstall", fixture.ID(), "--yes"))
}

func TestIssue1021UninstallOfAnAbsentProjectPackConverges(t *testing.T) {
	pack := testsupport.SkillVariants("issue1021-absent")
	opts, project := issue1021Project(t, pack)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	want := "missing is not installed in the project; no changes\n"
	assertConverged := func(stage string) {
		t.Helper()
		for _, args := range [][]string{{"uninstall", "missing"}, {"uninstall", "missing", "--yes"}, {"uninstall", "missing", "--dry-run"}} {
			out, err := executeCommand(t, NewRootCommand(opts), args...)
			if err != nil || out != want {
				t.Fatalf("%s %v: err=%v\ngot  %q\nwant %q", stage, args, err, out, want)
			}
		}
		out, err := executeCommand(t, NewRootCommand(opts), "uninstall", "missing", "--yes", "--json")
		var result projectUninstallApplyReport
		if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Report != "project-uninstall-apply" || result.Status != "no-op" {
			t.Fatalf("%s --json: err=%v\n%s", stage, err, out)
		}
		assertProjectStructuredOutput(t, root, "project-apply.schema.json", out)
	}
	assertConverged("without packy.json")

	if out, err := executeCommand(t, NewRootCommand(opts), "install", pack.ID(), "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	before := snapshotTree(t, project)
	assertConverged("with an undeclared Pack")
	if snapshotTree(t, project) != before {
		t.Fatal("uninstall of an undeclared Pack changed the project")
	}
}

func TestIssue1021UninstallOfAnAbsentProjectSurfaceConverges(t *testing.T) {
	pack := testsupport.SkillVariants("issue1021-absent-surface")
	opts, project := issue1021Project(t, pack)
	run := func(args ...string) string {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	run("install", pack.ID(), "--surface", "agents", "--yes")
	want := pack.ID() + " is not installed on claude in the project; no changes\n"
	assertConverged := func(stage string) {
		t.Helper()
		before := snapshotTree(t, project)
		if out := run("uninstall", pack.ID(), "--surface", "claude", "--yes"); out != want {
			t.Fatalf("%s: got %q, want %q", stage, out, want)
		}
		var result projectUninstallApplyReport
		if out := run("uninstall", pack.ID(), "--surface", "claude", "--yes", "--json"); json.Unmarshal([]byte(out), &result) != nil || result.Status != "no-op" {
			t.Fatalf("%s --json:\n%s", stage, out)
		}
		if snapshotTree(t, project) != before {
			t.Fatalf("%s: uninstall of an absent surface changed the project", stage)
		}
	}
	assertConverged("never installed")
	run("install", pack.ID(), "--surface", "claude", "--yes")
	run("uninstall", pack.ID(), "--surface", "claude", "--yes")
	assertConverged("after uninstall")
}

func TestIssue1021UninstallRemovesProjectionParentsItLeavesEmpty(t *testing.T) {
	pack := testsupport.SkillVariants("issue1021-parents")
	opts, project := issue1021Project(t, pack)
	run := func(args ...string) {
		t.Helper()
		if out, err := executeCommand(t, NewRootCommand(opts), args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	run("install", pack.ID(), "--surface", "agents", "--yes")
	run("install", pack.ID(), "--surface", "claude", "--yes")
	run("uninstall", pack.ID(), "--yes")
	for _, parent := range []string{".agents", ".claude"} {
		if _, err := os.Lstat(filepath.Join(project, parent)); !os.IsNotExist(err) {
			t.Fatalf("uninstall left the empty projection parent %s: %v", parent, err)
		}
	}

	userSkill := filepath.Join(project, ".agents", "skills", "mine", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(userSkill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userSkill, []byte("user skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("install", pack.ID(), "--surface", "agents", "--yes")
	run("uninstall", pack.ID(), "--yes")
	if got := readFileString(t, userSkill); got != "user skill\n" {
		t.Fatalf("user skill = %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(project, ".agents", "skills"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "mine" {
		t.Fatalf("non-empty .agents/skills = %v, %v", entries, err)
	}
}

func issue1021InstalledNotRequiredPack(t *testing.T, id string) (app.Options, string) {
	t.Helper()
	pack := testsupport.SkillVariants(id)
	opts, _ := issue1021Project(t, pack)
	if out, err := executeCommand(t, NewRootCommand(opts), "install", pack.ID(), "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	return opts, pack.ID() + " " + pack.Manifest().Version + " on agents needs no runtime activation in the project; no changes\n"
}

func TestIssue1021ProjectDeactivationOfANotRequiredPackNamesItsVersion(t *testing.T) {
	opts, want := issue1021InstalledNotRequiredPack(t, "issue1021-deactivate")
	for _, args := range [][]string{{"--yes"}, {}} {
		out, err := executeCommand(t, NewRootCommand(opts), append([]string{"deactivate", "issue1021-deactivate", "--surface", "agents", "--project"}, args...)...)
		if err != nil || out != want {
			t.Fatalf("deactivate %v: err=%v\ngot  %q\nwant %q", args, err, out, want)
		}
	}
	out, err := executeCommand(t, NewRootCommand(opts), "deactivate", "issue1021-deactivate", "--surface", "agents", "--project", "--json")
	var preview projectDeactivationPreviewReport
	if err != nil || json.Unmarshal([]byte(out), &preview) != nil || preview.Runtime != lifecycle.ProjectRuntimeNotRequired || preview.Pack.Version == "" || preview.Disposition != lifecycle.ProjectDeactivationConverged {
		t.Fatalf("deactivate --json: err=%v\n%s", err, out)
	}
}

func TestIssue1021ProjectActivationOfANotRequiredPackConverges(t *testing.T) {
	opts, want := issue1021InstalledNotRequiredPack(t, "issue1021-activate")
	for _, args := range [][]string{{"--yes"}, {}, {"--dry-run"}} {
		out, err := executeCommand(t, NewRootCommand(opts), append([]string{"activate", "issue1021-activate", "--surface", "agents", "--project"}, args...)...)
		if err != nil || out != want {
			t.Fatalf("activate %v: err=%v\ngot  %q\nwant %q", args, err, out, want)
		}
	}
}
