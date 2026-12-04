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
	"github.com/yersonargotev/packy/internal/projectcontract"
)

type issue973Project struct {
	options  app.Options
	terminal *fakeTerminal
	project  string
	packID   string
}

func newIssue973Project(t *testing.T, pack testsupport.Fixture, install ...string) issue973Project {
	t.Helper()
	terminal := &fakeTerminal{interactive: false}
	opts := newSyntheticCLIFixture(t, terminal, pack).options
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	setup := issue973Project{options: opts, terminal: terminal, project: project, packID: pack.ID()}
	if out, err := setup.run(t, append(append([]string{"install", pack.ID()}, install...), "--yes")...); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	return setup
}

func (p issue973Project) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return executeCommand(t, NewRootCommand(p.options), args...)
}

func (p issue973Project) update(t *testing.T, surface string, args ...string) (string, error) {
	t.Helper()
	return p.run(t, append([]string{"update", p.packID, "--surface", surface, "--project"}, args...)...)
}

func (p issue973Project) selection(t *testing.T, surface capabilitypack.Surface) capabilitypack.ResourceSelection {
	t.Helper()
	installation, err := capabilitypack.LoadProjectInstallation(projectcontract.Files{}, p.project)
	if err != nil {
		t.Fatal(err)
	}
	for _, pack := range installation.Manifest.Packs {
		for _, intent := range pack.SurfaceIntents {
			if pack.ID == p.packID && intent.Surface == surface {
				return intent.Selection
			}
		}
	}
	t.Fatalf("project does not install %s on %s", p.packID, surface)
	return capabilitypack.ResourceSelection{}
}

func (p issue973Project) verify(t *testing.T) {
	t.Helper()
	if out, err := p.run(t, "verify"); err != nil {
		t.Fatalf("verify: %v\n%s", err, out)
	}
}

func issue973Roots(selection capabilitypack.ResourceSelection) string {
	roots := make([]string, 0, len(selection.Roots))
	for _, root := range selection.Roots {
		roots = append(roots, root.String())
	}
	return string(selection.Mode) + "[" + strings.Join(roots, ",") + "]"
}

func issue973Exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestIssue973ProjectUpdateReplacesResourceSelection(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect"), "--surface", "claude", "--resource", "skill:helper")
	helper := filepath.Join(p.project, ".claude", "skills", "helper")
	instructions := filepath.Join(p.project, "CLAUDE.md")

	out, err := p.update(t, "claude", "--resource", "skill:helper", "--resource", "instruction:guidance", "--yes")
	if err != nil || !strings.Contains(out, "Updated ") {
		t.Fatalf("add a root: %v\n%s", err, out)
	}
	if got := issue973Roots(p.selection(t, capabilitypack.SurfaceClaude)); got != "custom[instruction:guidance,skill:helper]" {
		t.Fatalf("selection after adding a root = %s", got)
	}
	if !issue973Exists(t, helper) || !issue973Exists(t, instructions) {
		t.Fatalf("added root was not projected beside the kept one\n%s", out)
	}
	p.verify(t)

	out, err = p.update(t, "claude", "--resource", "instruction:guidance", "--yes")
	if err != nil || !strings.Contains(out, "Retirement: skill:helper -> .claude/skills/helper") {
		t.Fatalf("retire a root: %v\n%s", err, out)
	}
	if got := issue973Roots(p.selection(t, capabilitypack.SurfaceClaude)); got != "custom[instruction:guidance]" {
		t.Fatalf("selection after retiring a root = %s", got)
	}
	if issue973Exists(t, helper) {
		t.Fatal("retired root projection remains")
	}
	lock := readFileString(t, filepath.Join(p.project, "packy.lock.json"))
	if strings.Contains(lock, "skill:helper") || strings.Contains(lock, ".claude/skills/helper") {
		t.Fatalf("lock still records the retired root:\n%s", lock)
	}
	p.verify(t)

	out, err = p.update(t, "claude", "--all-resources", "--yes")
	if err != nil || !strings.Contains(out, "Updated ") {
		t.Fatalf("select the whole Pack: %v\n%s", err, out)
	}
	statusJSON, err := p.run(t, "status", p.packID, "--surface", "claude", "--project", "--json")
	var status capabilitypack.JSONProjectStatusReport
	if err != nil || json.Unmarshal([]byte(statusJSON), &status) != nil || len(status.Packs) != 1 {
		t.Fatalf("status: %v\n%s", err, statusJSON)
	}
	if status.Packs[0].Pack.Selection.Mode != capabilitypack.SelectionAll {
		t.Fatalf("status selection = %#v", status.Packs[0].Pack.Selection)
	}
	for _, target := range []string{".claude/skills/helper", ".claude/skills/workflow", ".claude/agents/reviewer.md"} {
		if !issue973Exists(t, filepath.Join(p.project, filepath.FromSlash(target))) {
			t.Fatalf("whole-Pack selection did not project %s", target)
		}
	}
	notices := readFileString(t, filepath.Join(p.project, "PACKY-NOTICES.md"))
	if !strings.Contains(notices, "Apache-2.0") {
		t.Fatalf("whole-Pack notices were not updated:\n%s", notices)
	}
	p.verify(t)

	out, err = p.update(t, "claude", "--all-resources", "--yes")
	if err != nil || !strings.Contains(out, "; no changes") {
		t.Fatalf("repeated reselection: %v\n%s", err, out)
	}
	out, err = p.update(t, "claude", "--all-resources", "--yes", "--json")
	if err != nil {
		t.Fatalf("repeated reselection as JSON: %v\n%s", err, out)
	}
	var result capabilitypack.ProjectInstallApplyResult
	if json.Unmarshal([]byte(out), &result) != nil || result.Report != "project-install-apply" || result.Status != "no-op" {
		t.Fatalf("repeated reselection JSON is not one no-op result:\n%s", out)
	}
}

func TestIssue973ProjectUpdateWithoutSelectionFlagsKeepsTheSelection(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-keep"), "--surface", "claude", "--resource", "skill:helper")
	out, err := p.update(t, "claude", "--yes")
	if err != nil || !strings.Contains(out, "; no changes") {
		t.Fatalf("update without selection flags: %v\n%s", err, out)
	}
	if got := issue973Roots(p.selection(t, capabilitypack.SurfaceClaude)); got != "custom[skill:helper]" {
		t.Fatalf("selection = %s", got)
	}
	out, err = p.update(t, "claude", "--resource", "skill:helper", "--yes")
	if err != nil || !strings.Contains(out, "; no changes") {
		t.Fatalf("identical reselection: %v\n%s", err, out)
	}
}

func TestIssue973ProjectReselectionDryRunAndMissingConsentMutateNothing(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-dry"), "--surface", "claude", "--resource", "skill:helper")
	before := snapshotTree(t, p.project)
	for _, test := range []struct {
		args []string
		want string
	}{
		{args: []string{"--resource", "instruction:guidance", "--dry-run"}, want: "Retirement: skill:helper -> .claude/skills/helper"},
		{args: []string{"--all-resources", "--dry-run"}, want: "Selection: all"},
	} {
		args := test.args
		out, err := p.update(t, "claude", args...)
		if err != nil || !strings.Contains(out, "Project update dry-run\n") || !strings.Contains(out, test.want) {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if snapshotTree(t, p.project) != before {
			t.Fatalf("%v mutated the project", args)
		}
	}
	out, err := p.update(t, "claude", "--resource", "instruction:guidance")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("reselection without a terminal or --yes = %v\n%s", err, out)
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("unapproved reselection mutated the project")
	}
}

func TestIssue973SelectionFlagsAreValidatedBeforePreview(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-args"), "--surface", "claude", "--resource", "skill:helper")
	before := snapshotTree(t, p.project)
	for _, test := range []struct {
		args []string
		want string
	}{
		{args: []string{"update", p.packID, "--surface", "claude", "--project", "--resource", "skill:helper", "--all-resources"}, want: "mutually exclusive"},
		{args: []string{"update", p.packID, "--surface", "claude", "--resource", "skill:helper"}, want: "--project"},
		{args: []string{"update", p.packID, "--surface", "claude", "--all-resources"}, want: "--project"},
		{args: []string{"update", p.packID, "--surface", "claude", "--project", "--resource", "skill"}, want: "canonical kind:id"},
	} {
		out, err := p.run(t, test.args...)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%v = %v; want %q\n%s", test.args, err, test.want, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasSuffix(line, " preview") || strings.HasSuffix(line, " dry-run") {
				t.Fatalf("%v previewed before rejecting its arguments:\n%s", test.args, out)
			}
		}
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("rejected arguments mutated the project")
	}
}

func issue973InstallBlockers(t *testing.T, p issue973Project, args ...string) []capabilitypack.ProjectInstallBlocker {
	t.Helper()
	out, err := p.run(t, append(append([]string{"install", p.packID}, args...), "--dry-run", "--json")...)
	if err == nil {
		t.Fatalf("install %v was not blocked\n%s", args, out)
	}
	var failure struct {
		Preview capabilitypack.JSONProjectInstallPreview `json:"preview"`
	}
	if decodeErr := json.Unmarshal([]byte(out), &failure); decodeErr != nil {
		t.Fatalf("decode install failure report: %v\n%s", decodeErr, out)
	}
	report := failure.Preview
	if report.Disposition != capabilitypack.ProjectInstallBlocked {
		t.Fatalf("install disposition = %s", report.Disposition)
	}
	return report.Blockers
}

func TestIssue973InstallReportsADifferentSelectionOnAnIntactSurface(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-install"), "--surface", "claude", "--resource", "skill:helper")
	before := snapshotTree(t, p.project)
	for _, test := range []struct {
		args        []string
		remediation string
	}{
		{args: []string{"--surface", "claude", "--resource", "skill:helper", "--resource", "instruction:guidance"}, remediation: "packy update " + p.packID + " --surface claude --project --resource instruction:guidance --resource skill:helper"},
		{args: []string{"--surface", "claude", "--resource", "instruction:guidance"}, remediation: "packy update " + p.packID + " --surface claude --project --resource instruction:guidance --resource skill:helper"},
		{args: []string{"--surface", "claude"}, remediation: "packy update " + p.packID + " --surface claude --project --all-resources"},
	} {
		blockers := issue973InstallBlockers(t, p, test.args...)
		if len(blockers) != 1 || blockers[0].Code != "installed_selection_differs" || blockers[0].RemediationCommand != test.remediation || !strings.Contains(blockers[0].Remediation, "`"+test.remediation+"`") {
			t.Fatalf("install %v blockers = %#v", test.args, blockers)
		}
		human, err := p.run(t, append(append([]string{"install", p.packID}, test.args...), "--dry-run")...)
		if err == nil || !strings.Contains(human, "installed_selection_differs") || strings.Contains(human, "owned_drift") {
			t.Fatalf("human install %v: %v\n%s", test.args, err, human)
		}
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("blocked install mutated the project")
	}
	out, err := p.run(t, "install", p.packID, "--surface", "claude", "--resource", "skill:helper", "--yes")
	if err != nil || !strings.Contains(out, "; no changes") {
		t.Fatalf("matching install: %v\n%s", err, out)
	}
}

func TestIssue973InstallRemediationKeepsTheInstalledResources(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-union"), "--surface", "claude", "--resource", "skill:helper")
	blockers := issue973InstallBlockers(t, p, "--surface", "claude", "--resource", "instruction:guidance")
	if len(blockers) != 1 || blockers[0].Code != "installed_selection_differs" {
		t.Fatalf("install blockers = %#v", blockers)
	}
	command, ok := strings.CutPrefix(blockers[0].RemediationCommand, "packy ")
	if !ok {
		t.Fatalf("remediation command = %q", blockers[0].RemediationCommand)
	}
	if out, err := p.run(t, append(strings.Fields(command), "--yes")...); err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}
	if got := issue973Roots(p.selection(t, capabilitypack.SurfaceClaude)); got != "custom[instruction:guidance,skill:helper]" {
		t.Fatalf("selection after the remediation = %s", got)
	}
	for _, target := range []string{".claude/skills/helper", "CLAUDE.md"} {
		if !issue973Exists(t, filepath.Join(p.project, filepath.FromSlash(target))) {
			t.Fatalf("remediation left %s unprojected", target)
		}
	}
	lock := readFileString(t, filepath.Join(p.project, "packy.lock.json"))
	if !strings.Contains(lock, ".claude/skills/helper") || !strings.Contains(lock, "CLAUDE.md") {
		t.Fatalf("lock does not record both resources:\n%s", lock)
	}
	p.verify(t)
}

func TestIssue973InstallOfInstalledResourcesNamesNoCommand(t *testing.T) {
	p := newIssue973Project(t, testsupport.CapabilityRich("reselect-covered"), "--surface", "claude", "--resource", "skill:helper", "--resource", "instruction:guidance")
	before := snapshotTree(t, p.project)
	blockers := issue973InstallBlockers(t, p, "--surface", "claude", "--resource", "skill:helper")
	if len(blockers) != 1 || blockers[0].Code != "installed_selection_differs" || blockers[0].RemediationCommand != "" || blockers[0].Remediation != "no change is needed: the installed selection already includes the requested resources" {
		t.Fatalf("install blockers = %#v", blockers)
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("blocked install mutated the project")
	}
}

func TestIssue973TamperedContractStillReportsOwnedDrift(t *testing.T) {
	for _, test := range []struct {
		name   string
		target string
		args   []string
	}{
		{name: "lock with a different selection", target: "packy.lock.json", args: []string{"--surface", "claude"}},
		{name: "lock with the same selection", target: "packy.lock.json", args: []string{"--surface", "claude", "--resource", "skill:helper"}},
		{name: "projection with the same selection", target: ".claude/skills/helper/SKILL.md", args: []string{"--surface", "claude", "--resource", "skill:helper"}},
		{name: "projection the different selection drops", target: ".claude/skills/helper/SKILL.md", args: []string{"--surface", "claude", "--resource", "instruction:guidance"}},
		{name: "projection the different selection keeps", target: ".claude/skills/helper/SKILL.md", args: []string{"--surface", "claude", "--resource", "skill:helper", "--resource", "instruction:guidance"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newIssue973Project(t, testsupport.CapabilityRich("reselect-tamper"), "--surface", "claude", "--resource", "skill:helper")
			path := filepath.Join(p.project, filepath.FromSlash(test.target))
			content := readFileString(t, path)
			if test.target == "packy.lock.json" {
				content = strings.Replace(content, "\n", "\n ", 1)
			} else {
				content += "tampered\n"
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			blockers := issue973InstallBlockers(t, p, test.args...)
			drift := false
			for _, blocker := range blockers {
				if blocker.Code == "installed_selection_differs" {
					t.Fatalf("tampered contract reported a selection change: %#v", blockers)
				}
				drift = drift || blocker.Code == "owned_drift"
			}
			if !drift {
				t.Fatalf("tampered %s blockers = %#v", test.target, blockers)
			}
		})
	}
}

func TestIssue973ProjectUpdateOffersActivationForAnAddedResource(t *testing.T) {
	pack := testsupport.ExternalToolCompanion("reselect-activation")
	p := newIssue973Project(t, pack, "--surface", "agents", "--resource", "skill:notes")
	p.terminal.interactive = true
	p.terminal.answers = []bool{true, false}

	out, err := p.update(t, "agents", "--resource", "skill:notes", "--resource", "skill:memory")
	if err != nil {
		t.Fatalf("reselection that needs activation: %v\n%s", err, out)
	}
	if len(p.terminal.prompts) != 2 || !strings.Contains(p.terminal.prompts[1], "personal project activation") {
		t.Fatalf("prompts = %q\n%s", p.terminal.prompts, out)
	}
	want := "activate later with `packy activate " + p.packID + " --surface agents --project`"
	if !strings.Contains(out, "Updated ") || !strings.Contains(out, "Project activation preview") || !strings.Contains(out, want) {
		t.Fatalf("update did not offer activation like install:\n%s", out)
	}
	p.verify(t)
}
