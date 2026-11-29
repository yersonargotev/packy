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

func issue1021Project(t *testing.T, pack testsupport.Fixture) (Options, string) {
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
	pack := testsupport.CapabilityRich("issue1021-approvals")
	opts, project := issue1021Project(t, pack)
	run := func(args ...string) string {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	assertApprovalsPrintedOnce(t, run("install", pack.ID(), "--surface", "claude", "--resource", "skill:helper", "--yes"))
	installation, err := capabilitypack.LoadProjectInstallation(project)
	if err != nil {
		t.Fatal(err)
	}
	installation.Lock.Receipts[0].Sensitive = []capabilitypack.ProjectSensitiveDisclosure{{
		Category: capabilitypack.ProjectActivationTrust, Surface: capabilitypack.SurfaceClaude,
		Resource: capabilitypack.ResourceIdentity{Kind: "skill", ID: "helper"}, Detail: "host-owned-runtime-consent",
	}}
	lock, err := json.MarshalIndent(installation.Lock, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), append(lock, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	assertApprovalsPrintedOnce(t, run("activate", pack.ID(), "--surface", "claude", "--project", "--yes"))
	assertApprovalsPrintedOnce(t, run("deactivate", pack.ID(), "--surface", "claude", "--project", "--yes"))
	run("activate", pack.ID(), "--surface", "claude", "--project", "--yes")
	assertApprovalsPrintedOnce(t, run("uninstall", pack.ID(), "--yes"))
}
