package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func newIssue978Fixture(t *testing.T) (syntheticCLIFixture, string, string) {
	t.Helper()
	pack := testsupport.SkillVariants("summary")
	return newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack), pack.Manifest().ID, pack.CurrentVersion()
}

func assertNoEvidenceLines(t *testing.T, out string) {
	t.Helper()
	for _, hidden := range []string{"Digest:", "Intent revision:", "Definition:", "Binding:", "Root selection:", "All selection:", "Resource graph:", "Readiness condition:", "Observed evidence:", "Pending evidence:", "Contract diff baseline:", "Action facts:", "Apply result facts:", "Evidence:"} {
		if strings.Contains(out, hidden) {
			t.Fatalf("Lifecycle summary shows %q:\n%s", hidden, out)
		}
	}
}

func TestIssue978DefaultPreviewIsALifecycleSummary(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--resource", "skill:guide", "--dry-run")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	for _, want := range []string{"Activation dry-run plan plan-", "Pack: " + packID + " " + version, "Surface: agents", "Selection mode: custom", "Selection root: skill:guide", "Contract diff: added=", "Expected readiness:", "Plan disposition: applicable", "Phase: reversible-local (approval required)", "  - copy complete skill guide at "} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary missing %q:\n%s", want, out)
		}
	}
	if lines := strings.Count(out, "\n"); lines > 20 {
		t.Fatalf("one-skill summary has %d lines:\n%s", lines, out)
	}
}

func TestIssue978ApplyEndsWithOneResultLineAndRepeatIsOneLine(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes")
	if err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	if want := "\nActivated " + packID + " " + version + " on agents: 1 projections verified\n"; !strings.HasSuffix(out, want) {
		t.Fatalf("Apply does not end with %q:\n%s", want, out)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes")
	if want := packID + " " + version + " on agents is already active; no changes\n"; err != nil || out != want {
		t.Fatalf("no-op activate: err=%v\ngot %q\nwant %q", err, out, want)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "deactivate", packID, "--surface", "agents", "--yes")
	if want := "\nDeactivated " + packID + " " + version + " on agents: 1 projections verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("deactivate: err=%v\n%s", err, out)
	}
}

func TestIssue978BlockedPreviewShowsEachBlockerBeforeTheDisposition(t *testing.T) {
	fixture, packID, _ := newIssue978Fixture(t)
	foreign := filepath.Join(fixture.home, ".agents", "skills", "guide")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("foreign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--dry-run")
	if err == nil {
		t.Fatalf("blocked preview succeeded:\n%s", out)
	}
	blocker, disposition := strings.Index(out, "Blocker: ownership skill:guide — "), strings.Index(out, "Plan disposition: blocked")
	if blocker < 0 || disposition < blocker || strings.Contains(out, "Phase:") {
		t.Fatalf("blocked summary:\n%s", out)
	}
}

func TestIssue978StatusShowsOnlyProjectionsThatNeedAttention(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	out, err := executeCommand(t, NewRootCommand(fixture.options), "status", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	if !strings.HasPrefix(out, packID+" "+version+" on agents\n") || !strings.HasSuffix(out, "Pending human actions: none\n") || strings.Contains(out, "Projection: ") {
		t.Fatalf("verified status summary:\n%s", out)
	}
	if err := os.RemoveAll(filepath.Join(fixture.home, ".agents", "skills", "guide")); err != nil {
		t.Fatal(err)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "status", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("status after removal: %v\n%s", err, out)
	}
	if strings.Count(out, "Projection: ") != 1 || !strings.Contains(out, "Projection: skill:guide target=") || !strings.Contains(out, "health=missing") {
		t.Fatalf("missing projection status summary:\n%s", out)
	}
}

func TestIssue978ProjectInstallIsALifecycleSummary(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--dry-run")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	for _, want := range []string{"Project install dry-run", "Pack: " + packID + " " + version, "Selection: all", "Projection: skill:guide -> .agents/skills/guide", "Blockers: none", "Disposition: previewable"} {
		if !strings.Contains(out, want) {
			t.Fatalf("project summary missing %q:\n%s", want, out)
		}
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--yes")
	if want := "\nInstalled " + packID + " " + version + " on agents in project: 1 projections verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("install: err=%v\n%s", err, out)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--yes")
	if want := packID + " " + version + " on agents is already installed in the project; no changes\n"; err != nil || out != want {
		t.Fatalf("no-op install: err=%v\ngot %q\nwant %q", err, out, want)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "uninstall", packID, "--surface", "agents", "--yes")
	if want := "\nUninstalled " + packID + " " + version + " on agents in project: 1 projections verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("uninstall: err=%v\n%s", err, out)
	}
}

func TestIssue978VerboseWithJSONIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		{"activate", "matty", "--surface", "agents", "--verbose"},
		{"activate", "matty", "--surface", "agents", "--project", "--verbose"},
		{"update", "matty", "--surface", "agents", "--verbose"},
		{"deactivate", "matty", "--surface", "agents", "--verbose"},
		{"install", "matty", "--surface", "agents", "--dry-run", "--verbose"},
		{"uninstall", "matty", "--verbose"},
		{"status", "matty", "--surface", "agents", "--verbose"},
	} {
		assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, args[0])
	}
}

func TestIssue978VerboseStatusNeedsOneGlobalPack(t *testing.T) {
	for _, args := range [][]string{{"status", "--verbose"}, {"status", "matty", "--project", "--verbose"}} {
		out, err := executeCommand(t, NewRootCommand(bareOptions(t)), args...)
		if err == nil || failurecode.Of(err) != failurecode.UsageError || !strings.Contains(err.Error(), "--verbose is valid only for status of one pack") {
			t.Fatalf("%v: err=%v\n%s", args, err, out)
		}
	}
}
