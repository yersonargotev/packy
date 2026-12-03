package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

type issue1086Host struct {
	fixture  syntheticCLIFixture
	terminal *fakeTerminal
	packID   string
}

func newIssue1086Host(t *testing.T, pack testsupport.Fixture) issue1086Host {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true}
	return issue1086Host{fixture: newSyntheticCLIFixture(t, terminal, pack), terminal: terminal, packID: pack.Manifest().ID}
}

func (h issue1086Host) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	status := Execute(context.Background(), h.fixture.options, args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func (h issue1086Host) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	status, stdout, stderr := h.run(args...)
	if status != 0 {
		t.Fatalf("%v: status=%d\n%s%s", args, status, stdout, stderr)
	}
	return stdout
}

func (h issue1086Host) evidencePath() string {
	return filepath.Join(h.fixture.home, ".packy", "controlled-checks.json")
}

// assertCheckRefused runs the preview and the recording form of check and
// requires both to fail before any preview, approval prompt, or evidence.
func (h issue1086Host) assertCheckRefused(t *testing.T, remediation string, scope ...string) {
	t.Helper()
	for _, mode := range [][]string{{"--dry-run"}, {"--result", "positive"}} {
		args := append(append([]string{"check", h.packID, "--surface", "agents"}, scope...), mode...)
		status, stdout, stderr := h.run(args...)
		if status == 0 || strings.Contains(stdout+stderr, "Controlled runtime check") || !strings.Contains(stderr, remediation) {
			t.Fatalf("%v: status=%d, want a refusal naming %q\nstdout:\n%s\nstderr:\n%s", args, status, remediation, stdout, stderr)
		}
	}
	if h.terminal.calls != 0 {
		t.Fatalf("check prompted %d times for a Pack it refuses", h.terminal.calls)
	}
	if _, err := os.Stat(h.evidencePath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused check wrote evidence: %v", err)
	}
}

func TestIssue1086CheckRefusesAGlobalPackThatIsNotActive(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, issue1086Host){
		"never activated": func(*testing.T, issue1086Host) {},
		"deactivated": func(t *testing.T, h issue1086Host) {
			h.mustRun(t, "activate", h.packID, "--surface", "agents", "--resource", "skill:helper", "--yes")
			h.mustRun(t, "deactivate", h.packID, "--surface", "agents", "--yes")
		},
	} {
		t.Run(name, func(t *testing.T) {
			host := newIssue1086Host(t, testsupport.CapabilityRich("issue1086-global"))
			setup(t, host)
			remediation := "packy activate issue1086-global --surface agents"
			host.assertCheckRefused(t, remediation, "--resource", "skill:helper")
			report := assertFailureReport(t, failureTrigger{options: func(*testing.T) app.Options { return host.fixture.options }, args: []string{"check", host.packID, "--surface", "agents", "--resource", "skill:helper", "--dry-run"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.NotInstalled}, "check")
			if !strings.Contains(report, remediation) {
				t.Fatalf("failure report omits the remediation:\n%s", report)
			}
		})
	}
}

func TestIssue1086ProjectCheckRefusesAPackWithoutAProjectReceipt(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, issue1086Host){
		"no project installation": func(*testing.T, issue1086Host) {},
		"installed on another surface": func(t *testing.T, h issue1086Host) {
			h.mustRun(t, "install", h.packID, "--surface", "claude", "--resource", "instruction:guidance", "--yes")
		},
	} {
		t.Run(name, func(t *testing.T) {
			host := newIssue1086Host(t, testsupport.PortableAllSurfaces("issue1086-project"))
			setup(t, host)
			remediation := "packy install issue1086-project --surface agents"
			host.assertCheckRefused(t, remediation, "--project")
			report := assertFailureReport(t, failureTrigger{options: func(*testing.T) app.Options { return host.fixture.options }, args: []string{"check", host.packID, "--surface", "agents", "--project", "--dry-run"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.NotInstalled}, "check")
			if !strings.Contains(report, remediation) {
				t.Fatalf("failure report omits the remediation:\n%s", report)
			}
		})
	}
}

func TestIssue1086CheckOfAPartialSelectionCoversOnlyItsInstalledClosure(t *testing.T) {
	host := newIssue1086Host(t, testsupport.CapabilityRich("issue1086-partial"))
	host.mustRun(t, "activate", host.packID, "--surface", "agents", "--resource", "skill:helper", "--yes")
	preview := func(t *testing.T, extra ...string) map[string]any {
		t.Helper()
		var report map[string]any
		out := host.mustRun(t, append([]string{"check", host.packID, "--surface", "agents", "--dry-run", "--json"}, extra...)...)
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return report
	}
	whole := preview(t)
	focused := preview(t, "--resource", "skill:helper")
	if whole["validity_identity"] != focused["validity_identity"] {
		t.Fatalf("--resource inside the active selection changed the checked identity: %v != %v", whole["validity_identity"], focused["validity_identity"])
	}
	for _, resource := range whole["resources"].([]any) {
		if identity := resource.(map[string]any); identity["kind"] == "skill" && identity["id"] == "workflow" {
			t.Fatalf("preview includes an unselected resource: %v", whole["resources"])
		}
	}
	status, stdout, stderr := host.run("check", host.packID, "--surface", "agents", "--dry-run", "--resource", "skill:workflow")
	if status == 0 || strings.Contains(stdout, "Controlled runtime check") || !strings.Contains(stderr, "skill:workflow") {
		t.Fatalf("--resource outside the active selection: status=%d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}

func TestIssue1086EvidenceOfADeactivatedPackCannotSatisfyRequireUsable(t *testing.T) {
	host := newIssue1086Host(t, testsupport.CapabilityRich("issue1086-usable"))
	host.mustRun(t, "activate", host.packID, "--surface", "agents", "--resource", "skill:helper", "--yes")
	host.mustRun(t, "check", host.packID, "--surface", "agents", "--result", "positive")
	host.mustRun(t, "status", host.packID, "--surface", "agents", "--require", "usable")
	host.mustRun(t, "deactivate", host.packID, "--surface", "agents", "--yes")
	if status, stdout, stderr := host.run("status", host.packID, "--surface", "agents", "--require", "usable"); status == 0 {
		t.Fatalf("status --require usable passed for an inactive Pack:\n%s%s", stdout, stderr)
	}
}
