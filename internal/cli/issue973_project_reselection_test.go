package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

type issue973Project struct {
	options  Options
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

func issue973InstallBlockers(t *testing.T, p issue973Project, args ...string) []capabilitypack.ProjectInstallBlocker {
	t.Helper()
	out, err := p.run(t, append(append([]string{"install", p.packID}, args...), "--dry-run", "--json")...)
	if err == nil {
		t.Fatalf("install %v was not blocked\n%s", args, out)
	}
	var report capabilitypack.JSONProjectInstallPreview
	if decodeErr := json.NewDecoder(strings.NewReader(out)).Decode(&report); decodeErr != nil {
		t.Fatalf("decode install preview: %v\n%s", decodeErr, out)
	}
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
		{args: []string{"--surface", "claude"}, remediation: "packy update " + p.packID + " --surface claude --project --all-resources"},
	} {
		blockers := issue973InstallBlockers(t, p, test.args...)
		if len(blockers) != 1 || blockers[0].Code != "installed_selection_differs" || !strings.Contains(blockers[0].Remediation, test.remediation) {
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
	if err != nil || !strings.Contains(out, "Verified no-op") {
		t.Fatalf("matching install: %v\n%s", err, out)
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
