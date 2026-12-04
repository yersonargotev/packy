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

type issue993Project struct {
	options  app.Options
	terminal *fakeTerminal
	home     string
	project  string
	packID   string
}

func activateIssue993Project(t *testing.T) issue993Project {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true}
	synthetic := testsupport.CapabilityRich("uninstall-order")
	fixture := newSyntheticCLIFixture(t, terminal, synthetic)
	p := issue993Project{options: fixture.options, terminal: terminal, home: fixture.home, project: t.TempDir(), packID: synthetic.Manifest().ID}
	writeTestGitWorktree(t, p.project)
	p.options.Getwd = func() (string, error) { return p.project, nil }
	if out, err := p.run(t, "install", p.packID, "--surface", "claude", "--resource", "skill:helper"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	installation, err := lifecycle.LoadProjectInstallation(projectcontract.Files{}, p.project)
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
	if err := os.WriteFile(filepath.Join(p.project, "packy.lock.json"), append(lock, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := p.run(t, "activate", p.packID, "--surface", "claude", "--project"); err != nil || !strings.Contains(out, "personal runtime activation verified") {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	p.terminal.calls, p.terminal.prompts = 0, nil
	return p
}

func (p issue993Project) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return executeCommand(t, NewRootCommand(p.options), args...)
}

func (p issue993Project) assertInstalledAndActive(t *testing.T) {
	t.Helper()
	status, err := p.run(t, "status", p.packID, "--surface", "claude", "--project")
	if err != nil || !strings.Contains(status, "Installation: installed") || !strings.Contains(status, "Runtime activation: active") {
		t.Fatalf("project status after a refused uninstall: %v\n%s", err, status)
	}
}

func (p issue993Project) activationRecords(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(p.home, ".packy", "projects", "*", "state-"+p.packID+"-claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestIssue993DeclinedProjectUninstallKeepsPersonalActivation(t *testing.T) {
	p := activateIssue993Project(t)
	p.terminal.answers = []bool{true, false}

	out, err := p.run(t, "uninstall", p.packID)
	if err == nil || !strings.Contains(err.Error(), "project uninstall was not approved") {
		t.Fatalf("declined uninstall: %v\n%s", err, out)
	}
	p.assertInstalledAndActive(t)
}

func TestIssue993BlockedProjectUninstallKeepsPersonalActivation(t *testing.T) {
	p := activateIssue993Project(t)
	skill := filepath.Join(p.project, ".claude", "skills", "helper", "SKILL.md")
	if err := os.WriteFile(skill, []byte("locally edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := p.run(t, "uninstall", p.packID)
	if err == nil || !strings.Contains(out, "Disposition: blocked") {
		t.Fatalf("drifted uninstall was not blocked: %v\n%s", err, out)
	}
	if p.terminal.calls != 0 {
		t.Fatalf("blocked uninstall asked for approval: %q", p.terminal.prompts)
	}
	if records := p.activationRecords(t); len(records) != 1 {
		t.Fatalf("blocked uninstall removed the personal activation record: %v", records)
	}
}

func TestIssue993ApprovedProjectUninstallRemovesProjectAndPersonalActivation(t *testing.T) {
	p := activateIssue993Project(t)

	out, err := p.run(t, "uninstall", p.packID)
	if err != nil || !strings.Contains(out, "Uninstalled ") || !strings.Contains(out, "personal runtime deactivation verified") {
		t.Fatalf("approved uninstall: %v\n%s", err, out)
	}
	if p.terminal.calls != 2 {
		t.Fatalf("approved uninstall asked %d approvals: %q", p.terminal.calls, p.terminal.prompts)
	}
	for _, name := range []string{"packy.json", "packy.lock.json"} {
		if _, err := os.Lstat(filepath.Join(p.project, name)); !os.IsNotExist(err) {
			t.Fatalf("approved uninstall retained %s: %v", name, err)
		}
	}
	if records := p.activationRecords(t); len(records) != 0 {
		t.Fatalf("approved uninstall retained the personal activation record: %v", records)
	}
}
