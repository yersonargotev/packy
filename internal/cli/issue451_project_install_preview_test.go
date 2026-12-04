package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/readiness"
)

func TestIssue451SyntheticAgentsProjectInstallPreviewIsCompleteAndEffectFree(t *testing.T) {
	synthetic := testsupport.PortableAllSurfaces("project-preview")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, synthetic)
	opts, home := fixture.options, fixture.home
	manifest := synthetic.Manifest()
	observedAt := time.Date(2026, time.August, 11, 3, 30, 0, 0, time.UTC)
	opts.Clock = func() time.Time { return observedAt }
	runner := opts.Runner.(*fakeRunner)
	project := filepath.Join(t.TempDir(), "project")
	nested := filepath.Join(project, "one", "two")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return nested, nil }
	beforeProject := snapshotTree(t, project)
	beforeHome := snapshotTree(t, home)
	beforeBundle := snapshotTree(t, fixture.catalogRoot)

	structured, err := executeCommand(t, NewRootCommand(opts), "install", manifest.ID, "--surface", "agents", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("JSON preview: %v\n%s", err, structured)
	}
	var report projectInstallPreviewReport
	if err := json.Unmarshal([]byte(structured), &report); err != nil {
		t.Fatalf("decode JSON preview: %v\n%s", err, structured)
	}
	notices := 0
	for _, resource := range manifest.Resources {
		if resource.Kind == "notice" {
			notices++
		}
	}
	if report.SchemaVersion != projectInstallPreviewSchemaVersion || report.Report != "project-install-preview" || !report.DryRun || report.ProjectRoot != "<project-root>" || report.Pack.ID != manifest.ID || report.Pack.Version != synthetic.CurrentVersion() || report.Surface != pack.SurfaceAgents || report.Selection.Mode != pack.SelectionAll || len(report.Selection.Resources) != len(manifest.Resources) || len(report.Projections) == 0 || report.Manifest.Path != "packy.json" || report.Lock.SchemaVersion != 2 || len(report.Lock.Receipts) != 1 || report.Notices.Path != "PACKY-NOTICES.md" || len(report.Notices.Contributions) != notices || len(report.Blockers) != 0 || report.Disposition != lifecycle.ProjectInstallPreviewable || report.ExpectedReadiness.Configured != readiness.ReadinessTrue || report.ExpectedReadiness.Usable != readiness.ReadinessUnknown || len(report.Conditions) == 0 {
		t.Fatalf("incomplete JSON preview: %#v", report)
	}

	human, err := executeCommand(t, NewRootCommand(opts), "install", manifest.ID, "--surface", "agents", "--dry-run", "--verbose")
	if err != nil {
		t.Fatalf("human preview: %v\n%s", err, human)
	}
	for _, want := range []string{
		"Project install dry-run", "Project root: <project-root>", "Pack: " + manifest.ID + " " + synthetic.CurrentVersion(), "Surface: agents",
		fmt.Sprintf("Selection: all (%d resources)", len(manifest.Resources)), "Manifest: packy.json", "Lock: packy.lock.json",
		fmt.Sprintf("Notices: PACKY-NOTICES.md (%d contributions)", notices), report.Projections[0].Target,
		"Reviewed Pack: " + manifest.ID + "@" + synthetic.CurrentVersion(), fmt.Sprintf("Lock receipt: %d resources, %d projections", len(report.Selection.Resources), len(report.Projections)),
		"Requirements: none", "Expected readiness: configured=true, authorized=unknown, usable=unknown", "Readiness condition:", "Blockers: none", "Disposition: previewable",
	} {
		if !strings.Contains(human, want) {
			t.Fatalf("human preview missing %q:\n%s", want, human)
		}
	}
	if again, repeatErr := executeCommand(t, NewRootCommand(opts), "install", manifest.ID, "--surface", "agents", "--dry-run", "--verbose"); repeatErr != nil || again != human {
		t.Fatalf("human preview is not deterministic: err=%v\nfirst=%s\nsecond=%s", repeatErr, human, again)
	}
	for _, condition := range report.Conditions {
		if condition.Freshness.ObservedAt != observedAt.Format(time.RFC3339) {
			t.Fatalf("readiness observation time = %q, want %q", condition.Freshness.ObservedAt, observedAt.Format(time.RFC3339))
		}
	}
	if again, repeatErr := executeCommand(t, NewRootCommand(opts), "install", manifest.ID, "--surface", "agents", "--dry-run", "--json"); repeatErr != nil || again != structured {
		t.Fatalf("preview is not deterministic: err=%v\nfirst=%s\nsecond=%s", repeatErr, structured, again)
	}
	if strings.Contains(human, project) || strings.Contains(structured, project) || strings.Contains(structured, home) || strings.Contains(structured, fixture.catalogRoot) {
		t.Fatalf("preview disclosed workstation paths: %s", structured)
	}
	if len(runner.calls) != 0 || snapshotTree(t, project) != beforeProject || snapshotTree(t, home) != beforeHome || snapshotTree(t, fixture.catalogRoot) != beforeBundle {
		t.Fatalf("preview caused effects: calls=%v", runner.calls)
	}
}

func TestIssue451ProjectInstallRequiresGitWorktreeAndDryRun(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("project-worktree")
	opts := newSyntheticCLIFixture(t, &fakeTerminal{}, pack).options
	packID := pack.Manifest().ID
	outside := t.TempDir()
	opts.Getwd = func() (string, error) { return outside, nil }
	if _, err := executeCommand(t, NewRootCommand(opts), "install", packID, "--surface", "agents", "--dry-run"); err == nil || !strings.Contains(err.Error(), "Git worktree") {
		t.Fatalf("outside-worktree error = %v", err)
	}
	writeTestGitWorktree(t, outside)
	if _, err := executeCommand(t, NewRootCommand(opts), "install", packID, "--surface", "agents"); err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("non-interactive mutation error = %v", err)
	}
}

func TestIssue451UnrepresentableProjectResourceIsNonActionable(t *testing.T) {
	pack := testsupport.CapabilityRich("project-unrepresentable")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	opts, home := fixture.options, fixture.home
	packID := pack.Manifest().ID
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	beforeProject, beforeHome := snapshotTree(t, project), snapshotTree(t, home)
	for _, args := range [][]string{
		{"install", packID, "--surface", "agents", "--dry-run"},
		{"install", packID, "--surface", "agents", "--dry-run", "--json"},
	} {
		out, err := executeCommand(t, NewRootCommand(opts), args...)
		if err == nil || !strings.Contains(out+err.Error(), "project Codex roles are unsupported") {
			t.Fatalf("unsupported required project role: %v\n%s", err, out)
		}
	}
	if snapshotTree(t, project) != beforeProject || snapshotTree(t, home) != beforeHome || len(opts.Runner.(*fakeRunner).calls) != 0 {
		t.Fatal("blocked preview caused effects")
	}
}

func writeTestGitWorktree(t *testing.T, root string) {
	t.Helper()
	gitDirectory := filepath.Join(root, ".git")
	for _, path := range []string{filepath.Join(gitDirectory, "objects"), filepath.Join(gitDirectory, "refs")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(gitDirectory, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
