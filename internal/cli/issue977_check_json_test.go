package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

type issue977Check struct {
	options  Options
	terminal *fakeTerminal
	packID   string
	evidence string
}

// newIssue977Check activates a synthetic Pack on Agents whose host reports a
// stable version, so a recorded positive result can satisfy --require usable.
func newIssue977Check(t *testing.T) issue977Check {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true, echo: true}
	pack := testsupport.CapabilityRich("issue977")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	layout := resolvePackTestLayout(t, opts.Env)
	opts.SurfaceAdapters = map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: &controlledCheckHostAdapter{
		delegate:    agents.NewSurfaceAdapter(opts.catalogRootOverride, layout.skills.Root(), layout.agents.RolesDir(), ""),
		hostVersion: "agents/v1",
	}}
	packID := pack.Manifest().ID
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

func issue977Report(t *testing.T, stdout string) map[string]any {
	t.Helper()
	documents := jsonDocuments(t, stdout)
	if len(documents) != 1 {
		t.Fatalf("stdout holds %d JSON documents:\n%s", len(documents), stdout)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	assertStructuredOutput(t, root, "controlled-check.schema.json", documents[0])
	var report map[string]any
	if err := json.Unmarshal([]byte(documents[0]), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestIssue977CheckDryRunJSONPrintsOnePreviewAndRecordsNothing(t *testing.T) {
	check := newIssue977Check(t)
	status, stdout, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--dry-run", "--json")
	if status != 0 {
		t.Fatalf("status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
	report := issue977Report(t, stdout)
	evidence, _ := report["current_evidence"].(map[string]any)
	if report["report"] != "controlled-check-preview" || report["pack"] != check.packID || report["scope"] != "global" || evidence["state"] != "unknown" {
		t.Fatalf("preview report = %s", stdout)
	}
	if check.terminal.calls != 0 {
		t.Fatal("dry run asked for approval")
	}
	check.assertNoEvidence(t)
}

func TestIssue977CheckResultJSONRecordsOneReportAfterApproval(t *testing.T) {
	check := newIssue977Check(t)
	status, stdout, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--result", "positive", "--json")
	if status != 0 {
		t.Fatalf("status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
	if check.terminal.calls != 1 || strings.Contains(stdout, "Record a positive") || !strings.Contains(stderr, check.terminal.prompts[0]) || !strings.Contains(stderr, "CONTROLLED RUNTIME CHECK PREVIEW") {
		t.Fatalf("approval prompt and preview must go to stderr only\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	report := issue977Report(t, stdout)
	recorded, _ := report["recorded_evidence"].(map[string]any)
	if report["report"] != "controlled-check-record" || recorded["state"] != "current" || recorded["result"] != "true" || recorded["validity_identity"] != report["validity_identity"] {
		t.Fatalf("record report = %s", stdout)
	}
	if status, stdout, stderr := check.run(t, "status", check.packID, "--surface", "agents", "--require", "usable"); status != 0 {
		t.Fatalf("status --require usable after recording: status=%d stderr=%s stdout=%s", status, stderr, stdout)
	}
}

func TestIssue977NonInteractiveCheckResultIsHumanOnly(t *testing.T) {
	for _, jsonOutput := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[jsonOutput], func(t *testing.T) {
			check := newIssue977Check(t)
			check.terminal.interactive = false
			args := []string{"check", check.packID, "--surface", "agents", "--result", "positive"}
			run := args
			if jsonOutput {
				run = append(slices.Clone(args), "--json")
			}
			status, stdout, stderr := check.run(t, run...)
			if status == 0 || !strings.Contains(stderr, errControlledCheckInteractiveRequired.Message) || check.terminal.calls != 0 {
				t.Fatalf("status=%d calls=%d stderr=%s", status, check.terminal.calls, stderr)
			}
			check.assertNoEvidence(t)
			if !jsonOutput {
				if !strings.HasPrefix(stdout, "CONTROLLED RUNTIME CHECK PREVIEW\n") {
					t.Fatalf("text preview changed:\n%s", stdout)
				}
				return
			}
			assertFailureReport(t, failureTrigger{
				options: func(*testing.T) Options { return check.options },
				args:    args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError,
			}, "check")
		})
	}
}

func TestIssue977CheckRejectsYesAsAnUnknownFlag(t *testing.T) {
	check := newIssue977Check(t)
	status, _, stderr := check.run(t, "check", check.packID, "--surface", "agents", "--result", "positive", "--yes")
	if status == 0 || !strings.Contains(stderr, "unknown flag: --yes") || check.terminal.calls != 0 {
		t.Fatalf("status=%d calls=%d stderr=%s", status, check.terminal.calls, stderr)
	}
	check.assertNoEvidence(t)
}
