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

type issue975Project struct {
	options  app.Options
	terminal *fakeTerminal
	project  string
	packID   string
	skill    string
	retained string
}

// installIssue975Project installs a skill Pack beside a second Pack so a
// complete uninstall leaves a verifiable contract behind.
func installIssue975Project(t *testing.T) issue975Project {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true}
	skillPack := testsupport.SkillVariants("drift-skill")
	retainedPack := testsupport.PortableAllSurfaces("drift-retained")
	fixture := newSyntheticCLIFixture(t, terminal, skillPack, retainedPack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	for _, id := range []string{skillPack.Manifest().ID, retainedPack.Manifest().ID} {
		if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", id, "--surface", "agents", "--yes"); err != nil {
			t.Fatalf("seed install %s: %v\n%s", id, err, out)
		}
	}
	return issue975Project{options: fixture.options, terminal: terminal, project: project, packID: skillPack.Manifest().ID, skill: filepath.Join(project, ".agents", "skills", "guide"), retained: retainedPack.Manifest().ID}
}

func (p issue975Project) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return executeCommand(t, NewRootCommand(p.options), args...)
}

func (p issue975Project) repairCommand() string {
	return "packy update " + p.packID + " --surface agents --project --force --yes"
}

func (p issue975Project) driftSkill(t *testing.T) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(p.skill, "SKILL.md"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("local edit\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func (p issue975Project) assertVerifyPasses(t *testing.T) {
	t.Helper()
	out, err := p.run(t, "verify")
	if err != nil || !strings.Contains(out, "findings: 0") {
		t.Fatalf("verify after repair: %v\n%s", err, out)
	}
}

func TestIssue975DriftFindingsNameTheOneWorkingRepairCommand(t *testing.T) {
	p := installIssue975Project(t)
	p.driftSkill(t)
	repair := p.repairCommand()
	forced := "packy uninstall " + p.packID + " --surface agents --force"

	out, err := p.run(t, "verify")
	if err == nil || !strings.Contains(out, "Remediation: "+repair) || strings.Contains(out, "named Pack install") {
		t.Fatalf("verify does not name the repair command %q: %v\n%s", repair, err, out)
	}

	out, err = p.run(t, "status", p.packID, "--surface", "agents", "--project", "--json")
	if err != nil {
		t.Fatalf("project status: %v\n%s", err, out)
	}
	var status capabilitypack.JSONProjectStatusReport
	if err := json.Unmarshal([]byte(out), &status); err != nil || len(status.Packs) != 1 {
		t.Fatalf("decode project status: %v\n%s", err, out)
	}
	if got := status.Packs[0].PendingHumanActions; len(got) != 1 || got[0] != repair {
		t.Fatalf("status pending human actions = %q, want [%q]", got, repair)
	}
	for _, blocker := range status.Packs[0].Blockers {
		if blocker.Code == "project_drift" && blocker.Remediation != repair {
			t.Fatalf("status drift blocker remediation = %q, want %q", blocker.Remediation, repair)
		}
	}

	before := snapshotTree(t, p.project)
	out, err = p.run(t, "install", p.packID, "--surface", "agents", "--yes")
	if err == nil || !strings.Contains(out, "owned_drift") || !strings.Contains(out, "remediation: "+repair) {
		t.Fatalf("blocked install does not name the repair command %q: %v\n%s", repair, err, out)
	}
	out, err = p.run(t, "uninstall", p.packID, "--surface", "agents", "--yes")
	if err == nil || !strings.Contains(out, "project_drift") || !strings.Contains(out, repair) || !strings.Contains(out, forced) || strings.Contains(out, "named Pack install") {
		t.Fatalf("blocked uninstall does not name %q and %q: %v\n%s", repair, forced, err, out)
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("blocked install or uninstall mutated the project")
	}

	if out, err := p.run(t, strings.Fields(repair)[1:]...); err != nil {
		t.Fatalf("printed repair command failed: %v\n%s", err, out)
	}
	p.assertVerifyPasses(t)
}

func TestIssue975ContractDriftNamesTheWorkingRepairCommand(t *testing.T) {
	for _, tc := range []struct{ target, code string }{
		{target: "packy.json", code: "manifest_lock_mismatch"},
		{target: "packy.lock.json", code: "project_drift"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			p := installIssue975Project(t)
			path := filepath.Join(p.project, tc.target)
			var document any
			if err := json.Unmarshal([]byte(readFileString(t, path)), &document); err != nil {
				t.Fatal(err)
			}
			reformatted, err := json.MarshalIndent(document, "", "    ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, reformatted, 0o644); err != nil {
				t.Fatal(err)
			}
			repair := p.repairCommand()
			out, err := p.run(t, "verify")
			if err == nil || !strings.Contains(out, "Finding: "+tc.code) || !strings.Contains(out, "Remediation: "+repair) || strings.Contains(out, "named Pack install") {
				t.Fatalf("%s drift does not name %q: %v\n%s", tc.target, repair, err, out)
			}
			if out, err := p.run(t, strings.Fields(repair)[1:]...); err != nil {
				t.Fatalf("printed repair command failed: %v\n%s", err, out)
			}
			p.assertVerifyPasses(t)
		})
	}
}

func TestIssue975ForcedUninstallRemovesReceiptOwnedDrift(t *testing.T) {
	p := installIssue975Project(t)
	p.driftSkill(t)
	before, approvals := snapshotTree(t, p.project), p.terminal.calls

	out, err := p.run(t, "uninstall", p.packID, "--force", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("forced uninstall dry-run JSON: %v\n%s", err, out)
	}
	var preview struct {
		DryRun         bool                                     `json:"dry_run"`
		Force          bool                                     `json:"force"`
		Disposition    capabilitypack.ProjectInstallDisposition `json:"disposition"`
		Blockers       []capabilitypack.ProjectInstallBlocker   `json:"blockers"`
		ForcedRemovals []capabilitypack.ProjectProjectionStatus `json:"forced_removals"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("decode forced uninstall preview: %v\n%s", err, out)
	}
	if !preview.DryRun || !preview.Force || preview.Disposition != capabilitypack.ProjectInstallPreviewable || len(preview.Blockers) != 0 {
		t.Fatalf("forced uninstall preview = %#v", preview)
	}
	if len(preview.ForcedRemovals) != 1 || preview.ForcedRemovals[0].Target != ".agents/skills/guide" || preview.ForcedRemovals[0].Health != "drifted" {
		t.Fatalf("forced removals = %#v", preview.ForcedRemovals)
	}

	out, err = p.run(t, "uninstall", p.packID, "--force", "--dry-run")
	if err != nil || !strings.Contains(out, "Remove drifted projection: skill:guide -> .agents/skills/guide") || !strings.Contains(out, "Disposition: previewable") {
		t.Fatalf("forced uninstall dry-run: %v\n%s", err, out)
	}
	if p.terminal.calls != approvals || snapshotTree(t, p.project) != before {
		t.Fatal("forced uninstall dry-run mutated the project")
	}

	out, err = p.run(t, "uninstall", p.packID, "--force", "--yes")
	if err != nil || !strings.Contains(out, "Uninstalled ") {
		t.Fatalf("forced uninstall: %v\n%s", err, out)
	}
	if _, err := os.Lstat(p.skill); !os.IsNotExist(err) {
		t.Fatalf("forced uninstall kept the drifted receipt-owned skill: %v", err)
	}
	out, err = p.run(t, "verify")
	if err != nil || !strings.Contains(out, "findings: 0") || strings.Contains(out, p.packID) {
		t.Fatalf("verify after forced uninstall: %v\n%s", err, out)
	}
}

func TestIssue975ForcedCompleteUninstallRemovesDriftOnOneOfSeveralSurfaces(t *testing.T) {
	p := installIssue975Project(t)
	if out, err := p.run(t, "install", p.packID, "--surface", "claude", "--yes"); err != nil {
		t.Fatalf("install on claude: %v\n%s", err, out)
	}
	claudeSkill := filepath.Join(p.project, ".claude", "skills", "guide")
	if err := os.WriteFile(filepath.Join(claudeSkill, "SKILL.md"), []byte("local edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, p.project)
	repair := "packy update " + p.packID + " --surface claude --project --force --yes"
	forced := "packy uninstall " + p.packID + " --force"

	out, err := p.run(t, "uninstall", p.packID, "--yes")
	if err == nil || !strings.Contains(out, repair+" to restore it, or "+forced+" to remove it") {
		t.Fatalf("blocked complete uninstall does not name %q and %q: %v\n%s", repair, forced, err, out)
	}
	out, err = p.run(t, "uninstall", p.packID, "--force", "--dry-run")
	if err != nil {
		t.Fatalf("forced complete uninstall dry-run: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Complete project Pack uninstall dry-run",
		"Remove drifted projection: skill:guide -> .claude/skills/guide",
		"Remove projection: skill:guide -> .agents/skills/guide",
		"Disposition: previewable",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("forced complete uninstall dry-run missing %q:\n%s", want, out)
		}
	}
	if snapshotTree(t, p.project) != before {
		t.Fatal("blocked or dry-run complete uninstall mutated the project")
	}

	out, err = p.run(t, "uninstall", p.packID, "--force", "--yes")
	if err != nil || !strings.Contains(out, "Uninstalled ") {
		t.Fatalf("forced complete uninstall: %v\n%s", err, out)
	}
	for _, target := range []string{p.skill, claudeSkill} {
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("forced complete uninstall retained %s: %v", target, err)
		}
	}
	out, err = p.run(t, "verify")
	if err != nil || !strings.Contains(out, "findings: 0") || strings.Contains(out, p.packID) {
		t.Fatalf("verify after forced complete uninstall: %v\n%s", err, out)
	}
}

func TestIssue975ForcedUninstallRefusesTargetsItCannotProve(t *testing.T) {
	t.Run("symlinked skill target", func(t *testing.T) {
		p := installIssue975Project(t)
		foreign := filepath.Join(t.TempDir(), "foreign-skill")
		if err := os.MkdirAll(foreign, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("foreign\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(p.skill); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(foreign, p.skill); err != nil {
			t.Fatal(err)
		}
		before, foreignBefore := snapshotTree(t, p.project), snapshotTree(t, foreign)
		out, err := p.run(t, "uninstall", p.packID, "--force", "--yes")
		if err == nil || !strings.Contains(out, "Disposition: blocked") || strings.Contains(out, "Remove drifted projection") {
			t.Fatalf("forced uninstall accepted a symlinked target: %v\n%s", err, out)
		}
		if snapshotTree(t, p.project) != before || snapshotTree(t, foreign) != foreignBefore {
			t.Fatal("refused forced uninstall mutated the project or the foreign tree")
		}
	})
	t.Run("shared instruction contribution", func(t *testing.T) {
		p := installIssue975Project(t)
		agents := filepath.Join(p.project, "AGENTS.md")
		content := readFileString(t, agents)
		edited := strings.Replace(content, "Synthetic guidance for every supported surface.", "Locally edited guidance.", 1)
		if edited == content {
			t.Fatalf("retained Pack guidance not found in AGENTS.md:\n%s", content)
		}
		if err := os.WriteFile(agents, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		before := snapshotTree(t, p.project)
		repair := "packy update " + p.retained + " --surface agents --project --force --yes"
		out, err := p.run(t, "uninstall", p.retained, "--force", "--yes")
		if err == nil || !strings.Contains(out, "project_drift") || !strings.Contains(out, repair) || strings.Contains(out, "--surface agents --force") {
			t.Fatalf("forced uninstall accepted a drifted shared contribution: %v\n%s", err, out)
		}
		if snapshotTree(t, p.project) != before {
			t.Fatal("refused forced uninstall mutated the project")
		}
	})
}
