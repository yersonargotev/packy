package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue966YesAppliesGlobalLifecycleWithoutTerminal(t *testing.T) {
	terminal := &fakeTerminal{interactive: false}
	pack := testsupport.SkillVariants("yes-global")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID

	out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--yes")
	if err != nil {
		t.Fatalf("activate --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, ": 1 projection verified\n") || !strings.Contains(out, "yes (--yes)") {
		t.Fatalf("activate --yes output:\n%s", out)
	}
	guidance := filepath.Join(home, ".agents", "skills", "guide", "SKILL.md")
	if _, err := os.Stat(guidance); err != nil {
		t.Fatalf("activation projection: %v", err)
	}

	out, err = executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents", "-y")
	if err != nil {
		t.Fatalf("deactivate -y: %v\n%s", err, out)
	}
	if !strings.Contains(out, ": 1 projection removed\n") {
		t.Fatalf("deactivate -y output:\n%s", out)
	}
	if _, err := os.Stat(guidance); !os.IsNotExist(err) {
		t.Fatalf("deactivation left projection: %v", err)
	}
	if terminal.calls != 0 {
		t.Fatalf("--yes asked the terminal %d times", terminal.calls)
	}
}

func TestIssue966YesKeepsJSONOutputParseable(t *testing.T) {
	terminal := &fakeTerminal{interactive: false}
	pack := testsupport.SkillVariants("yes-json")
	fixture := newSyntheticCLIFixture(t, terminal, pack)

	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents", "--yes", "--json")
	if err != nil {
		t.Fatalf("activate --yes --json: %v\n%s", err, out)
	}
	var report capabilitypack.JSONApplyResult
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Report != "pack-lifecycle-apply" || report.Plan.Operation != capabilitypack.OperationActivate {
		t.Fatalf("want one apply report embedding its plan: %v\n%s", err, out)
	}
}

func TestIssue966YesAppliesProjectLifecycleWithoutTerminal(t *testing.T) {
	terminal := &fakeTerminal{interactive: false}
	pack := testsupport.CapabilityRich("yes-project")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	project := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	packID := pack.Manifest().ID

	out, err := executeCommand(t, NewRootCommand(opts), append(issue452InstallArgs(packID), "--yes")...)
	if err != nil {
		t.Fatalf("install --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Installed ") {
		t.Fatalf("install --yes output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(project, "packy.json")); err != nil {
		t.Fatalf("project manifest: %v", err)
	}

	out, err = executeCommand(t, NewRootCommand(opts), "uninstall", packID, "--yes")
	if err != nil {
		t.Fatalf("uninstall --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Uninstalled ") {
		t.Fatalf("uninstall --yes output:\n%s", out)
	}
	if terminal.calls != 0 {
		t.Fatalf("--yes asked the terminal %d times", terminal.calls)
	}
}

func TestIssue966YesAppliesCandidateLifecycleWithoutTerminal(t *testing.T) {
	pack := testsupport.SkillVariants("yes-candidate", testsupport.SurfaceAgents)
	assets, _ := candidateTestAssets(t, strings.Repeat("a", 40), pack)
	workspace := filepath.Join(t.TempDir(), "workspace")
	terminal := &fakeTerminal{interactive: false}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	candidate := func(operation ...string) (string, error) {
		args := append([]string{"catalog", "candidate", "--snapshot", assets, "--workspace", workspace, "--"}, operation...)
		return executeCommand(t, NewRootCommand(fixture.options), args...)
	}
	if out, err := candidate("activate", pack.ID(), "--surface", "agents"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("candidate activate without --yes = %v\n%s", err, out)
	}
	for _, step := range []struct{ operation, outcome string }{{"activate", ": 1 projection verified\n"}, {"deactivate", ": 1 projection removed\n"}} {
		out, err := candidate(step.operation, pack.ID(), "--surface", "agents", "--yes")
		if err != nil || !strings.Contains(out, step.outcome) {
			t.Fatalf("candidate %s --yes: %v\n%s", step.operation, err, out)
		}
	}
	if terminal.calls != 0 {
		t.Fatalf("--yes asked the terminal %d times", terminal.calls)
	}
}

func TestIssue966ApplyWithoutTerminalOrYesSuggestsYes(t *testing.T) {
	terminal := &fakeTerminal{interactive: false, approve: true}
	pack, global := testsupport.CapabilityRich("no-yes"), testsupport.SkillVariants("no-yes-global")
	fixture := newSyntheticCLIFixture(t, terminal, pack, global)
	opts := fixture.options
	project := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	packID := pack.Manifest().ID

	for _, args := range [][]string{
		{"activate", global.Manifest().ID, "--surface", "agents"},
		issue452InstallArgs(packID),
	} {
		out, err := executeCommand(t, NewRootCommand(opts), args...)
		if err == nil || err.Error() != "Apply requires an interactive terminal or --yes" {
			t.Fatalf("%v error = %v\n%s", args, err, out)
		}
	}
	if terminal.calls != 0 {
		t.Fatalf("non-TTY requested approval")
	}
	for _, path := range []string{filepath.Join(fixture.home, ".packy", "packs.json"), filepath.Join(project, "packy.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s written: %v", path, err)
		}
	}
}

func TestIssue966DryRunWinsOverYes(t *testing.T) {
	terminal := &fakeTerminal{interactive: false}
	pack := testsupport.CapabilityRich("yes-dry-run")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home := fixture.options, fixture.home
	project := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	packID := pack.Manifest().ID

	for _, args := range [][]string{
		{"activate", packID, "--surface", "agents", "--resource", "skill:helper", "--dry-run"},
		append(issue452InstallArgs(packID), "--dry-run"),
	} {
		want, wantErr := executeCommand(t, NewRootCommand(opts), args...)
		if wantErr != nil {
			t.Fatalf("%v: %v\n%s", args, wantErr, want)
		}
		for _, yes := range []string{"--yes", "-y"} {
			out, err := executeCommand(t, NewRootCommand(opts), append(args, yes)...)
			if err != nil || out != want {
				t.Fatalf("%v %s error = %v, output differs from plain --dry-run:\n%s\nwant:\n%s", args, yes, err, out, want)
			}
		}
	}
	for _, path := range []string{filepath.Join(project, "packy.json"), filepath.Join(home, ".agents", "skills", "helper")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("dry run wrote %s: %v", path, err)
		}
	}
	if terminal.calls != 0 {
		t.Fatalf("dry run asked the terminal %d times", terminal.calls)
	}
}

func TestIssue966YesIsOfferedOnLifecycleCommandsButNotCheck(t *testing.T) {
	root := NewRootCommand(app.Options{})
	for _, name := range []string{"install", "uninstall", "activate", "update", "deactivate"} {
		command, _, err := root.Find([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		flag := command.Flags().Lookup("yes")
		if flag == nil || flag.Shorthand != "y" {
			t.Fatalf("%s --yes/-y = %#v", name, flag)
		}
	}
	check, _, err := root.Find([]string{"check"})
	if err != nil {
		t.Fatal(err)
	}
	if check.Flags().Lookup("yes") != nil || check.Flags().ShorthandLookup("y") != nil {
		t.Fatal("check offers --yes; recording a runtime result needs a human observation")
	}
}

func TestIssue966YesApprovesProjectUpdateDestructiveCleanup(t *testing.T) {
	workflow := testsupport.ResourceIdentity{Kind: "skill", ID: "workflow"}
	helper := testsupport.ResourceIdentity{Kind: "skill", ID: "helper"}
	pack := testsupport.CapabilityRich("yes-retirement").WithRetainedRequirements(workflow, helper)
	terminal := &fakeTerminal{interactive: true, approve: true}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", pack.ID(), "--surface", "claude", "--resource", workflow.String()); err != nil {
		t.Fatalf("install fixture: %v\n%s", err, out)
	}
	retiredPath := filepath.Join(project, ".claude", "skills", "helper", "SKILL.md")
	if _, err := os.Stat(retiredPath); err != nil {
		t.Fatalf("dependency was not installed: %v", err)
	}
	if err := pack.Candidate().WithRetainedRequirements(workflow).WriteCatalog(fixture.catalogRoot); err != nil {
		t.Fatal(err)
	}
	terminal.interactive, terminal.calls = false, 0

	out, err := executeCommand(t, NewRootCommand(fixture.options), "update", pack.ID(), "--surface", "claude", "--project", "--yes")
	if err != nil {
		t.Fatalf("update --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Approve destructive-cleanup phase") || !strings.Contains(out, "Updated ") {
		t.Fatalf("update --yes output:\n%s", out)
	}
	if _, err := os.Stat(retiredPath); !os.IsNotExist(err) {
		t.Fatalf("update --yes retained the retired projection: %v", err)
	}
	if terminal.calls != 0 {
		t.Fatalf("--yes asked the terminal %d times", terminal.calls)
	}
}

func TestLifecycleJSONWritesOneDocumentPerInvocation(t *testing.T) {
	terminal := &fakeTerminal{interactive: false}
	global, pack := testsupport.SkillVariants("one-doc-global"), testsupport.CapabilityRich("one-doc-project")
	fixture := newSyntheticCLIFixture(t, terminal, global, pack)
	opts := fixture.options
	project := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	globalID, packID := global.Manifest().ID, pack.Manifest().ID

	for _, step := range []struct {
		args   []string
		report string
	}{
		{[]string{"activate", globalID, "--surface", "agents", "--dry-run"}, "pack-lifecycle-preview"},
		{[]string{"activate", globalID, "--surface", "agents", "--yes"}, "pack-lifecycle-apply"},
		{[]string{"update", globalID, "--surface", "agents", "--yes"}, "pack-lifecycle-preview"},
		{[]string{"deactivate", globalID, "--surface", "agents", "--yes"}, "pack-lifecycle-apply"},
		{append(issue452InstallArgs(packID), "--dry-run"), "project-install-preview"},
		{append(issue452InstallArgs(packID), "--yes"), "project-install-apply"},
		{[]string{"update", packID, "--surface", "agents", "--project", "--yes"}, "project-install-apply"},
		{[]string{"activate", packID, "--surface", "agents", "--project", "--dry-run"}, "project-activation-preview"},
		{[]string{"deactivate", packID, "--surface", "agents", "--project", "--dry-run"}, "project-deactivation-preview"},
		{[]string{"uninstall", packID, "--dry-run"}, "project-uninstall-preview"},
		{[]string{"uninstall", packID, "--yes"}, "project-uninstall-apply"},
	} {
		out, err := executeCommand(t, NewRootCommand(opts), append(step.args, "--json")...)
		if err != nil {
			t.Fatalf("%v --json: %v\n%s", step.args, err, out)
		}
		var report struct {
			Report string `json:"report"`
		}
		if documents := jsonDocuments(t, out); len(documents) != 1 || json.Unmarshal([]byte(out), &report) != nil || report.Report != step.report {
			t.Fatalf("%v --json wrote %d documents, want one %s:\n%s", step.args, len(documents), step.report, out)
		}
	}
}
