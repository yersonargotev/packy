package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

type issue977Check struct {
	options  app.Options
	terminal *fakeTerminal
	packID   string
	evidence string
}

// newIssue977Check activates a synthetic Pack on Agents whose host reports a
// stable version, so a recorded positive result can satisfy --require usable.
func newIssue977Check(t *testing.T) issue977Check {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true, echo: true}
	synthetic := testsupport.CapabilityRich("issue977")
	fixture := newSyntheticCLIFixture(t, terminal, synthetic)
	opts := fixture.options
	layout := resolvePackTestLayout(t, opts.Env)
	opts.SurfaceAdapters = map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceAgents: &controlledCheckHostAdapter{
		delegate:    agents.NewSurfaceAdapter(opts.CatalogRoot, layout.skills.Root(), layout.agents.RolesDir(), ""),
		hostVersion: "agents/v1",
	}}
	packID := synthetic.Manifest().ID
	if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", "skill:helper"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	terminal.calls, terminal.prompts = 0, nil
	return issue977Check{options: opts, terminal: terminal, packID: packID, evidence: filepath.Join(fixture.home, ".packy", "controlled-checks.json")}
}

func (c issue977Check) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status := Execute(context.Background(), c.options, args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func (c issue977Check) assertNoEvidence(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(c.evidence); !os.IsNotExist(err) {
		t.Fatalf("controlled check evidence was written: %v", err)
	}
}

func TestIssue977CheckResultJSONRecordsOneReportAfterApproval(t *testing.T) {
	check := newIssue977Check(t)
	status, stdout, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--result", "positive", "--json")
	if status != 0 {
		t.Fatalf("status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
	if check.terminal.calls != 1 || strings.Contains(stdout, "Record a positive") || !strings.Contains(stderr, check.terminal.prompts[0]) || !strings.Contains(stderr, "Controlled runtime check preview") {
		t.Fatalf("approval prompt and preview must go to stderr only\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	var report map[string]any
	if err := json.Unmarshal([]byte(issue985Document(t, stdout, "controlled-check-record.schema.json")), &report); err != nil {
		t.Fatal(err)
	}
	recorded, _ := report["recorded_evidence"].(map[string]any)
	if report["report"] != "controlled-check-record" || recorded["state"] != "current" || recorded["result"] != "true" || recorded["validity_identity"] != report["validity_identity"] {
		t.Fatalf("record report = %s", stdout)
	}
	if status, stdout, stderr := check.run(t, "status", check.packID, "--surface", "agents", "--require", "usable"); status != 0 {
		t.Fatalf("status --require usable after recording: status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
}

// The --json case is asserted with both scopes in
// TestIssue985CheckDryRunReportsTheControlledCheckPreview.
func TestIssue977NonInteractiveCheckResultRecordsNothing(t *testing.T) {
	check := newIssue977Check(t)
	check.terminal.interactive = false
	status, stdout, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--result", "positive")
	if status == 0 || !strings.Contains(stderr, errControlledCheckInteractiveRequired.Message) || check.terminal.calls != 0 {
		t.Fatalf("status=%d calls=%d stderr=%s", status, check.terminal.calls, stderr)
	}
	if stdout != "" {
		t.Fatalf("check --result without a terminal printed a preview:\n%s", stdout)
	}
	check.assertNoEvidence(t)
}

func TestIssue977CheckRejectsYesAsAnUnknownFlag(t *testing.T) {
	check := newIssue977Check(t)
	status, _, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--result", "positive", "--yes")
	if status == 0 || !strings.Contains(stderr, "unknown flag: --yes") || check.terminal.calls != 0 {
		t.Fatalf("status=%d calls=%d stderr=%s", status, check.terminal.calls, stderr)
	}
	check.assertNoEvidence(t)
}

func TestIssue1015ProjectCheckResultJSONRecordsOneProjectReport(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("issue1015")
	terminal := &fakeTerminal{interactive: true, approve: true, echo: true}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	if stdout, stderr, status := runIssue985(t, opts, "install", "issue1015", "--surface", "agents", "--resource", "instruction:guidance"); status != 0 {
		t.Fatalf("install: status=%d stdout=%s stderr=%q", status, stdout, stderr)
	}
	terminal.calls, terminal.prompts = 0, nil
	stdout, stderr, status := runIssue985(t, opts, "check", "issue1015", "--surface", "agents", "--project", "--result", "positive", "--json")
	if status != 0 {
		t.Fatalf("status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
	if terminal.calls != 1 || strings.Contains(stdout, terminal.prompts[0]) || strings.Contains(stdout, "Controlled runtime check preview") || !strings.Contains(stderr, terminal.prompts[0]) || !strings.Contains(stderr, "Controlled runtime check preview") {
		t.Fatalf("approval prompt and preview must go to stderr only\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	var record controlledCheckRecordReport
	if err := json.Unmarshal([]byte(issue985Document(t, stdout, "controlled-check-record.schema.json")), &record); err != nil {
		t.Fatal(err)
	}
	recorded := record.RecordedEvidence
	if record.Report != "controlled-check-record" || record.Scope != lifecycle.ControlledCheckProject || record.ProjectDigest == "" || recorded.State != readiness.ControlledCheckCurrent || recorded.Result != readiness.ReadinessTrue || recorded.ValidityIdentity != record.ValidityIdentity {
		t.Fatalf("record report = %s", stdout)
	}
	stdout, stderr, status = runIssue985(t, opts, "check", "issue1015", "--surface", "agents", "--project", "--dry-run", "--json")
	if status != 0 || stderr != "" {
		t.Fatalf("dry run: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	var preview controlledCheckReport
	if err := json.Unmarshal([]byte(issue985Document(t, stdout, "controlled-check-preview.schema.json")), &preview); err != nil {
		t.Fatal(err)
	}
	current := preview.CurrentEvidence
	if current.State != readiness.ControlledCheckCurrent || current.Result != readiness.ReadinessTrue || current.ValidityIdentity != record.ValidityIdentity || preview.ProjectDigest != record.ProjectDigest {
		t.Fatalf("dry run after recording = %s", stdout)
	}
}
