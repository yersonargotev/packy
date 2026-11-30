package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

// issue1007Host runs the CLI with the production surface adapters: no test
// adapter observes or fakes host authorization.
type issue1007Host struct {
	options Options
	packID  string
}

func newIssue1007Host(t *testing.T, pack testsupport.Fixture) issue1007Host {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	if fixture.options.SurfaceAdapters != nil || fixture.options.ClaudeAuthorization != nil {
		t.Fatal("issue 1007 tests require the production surface adapters")
	}
	return issue1007Host{options: fixture.options, packID: pack.Manifest().ID}
}

func (h issue1007Host) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	status, stdout, stderr := h.execute(args...)
	return status, stdout + stderr
}

// mustRun returns only stdout, so a --json document can be validated.
func (h issue1007Host) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	status, stdout, stderr := h.execute(args...)
	if status != 0 {
		t.Fatalf("%v: status=%d\n%s%s", args, status, stdout, stderr)
	}
	return stdout
}

func (h issue1007Host) execute(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	status := Execute(context.Background(), h.options, args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func issue1007Repository(t *testing.T) string {
	t.Helper()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

var issue1007EvidenceActions = map[string][]string{
	"claude": {
		"provide explicit observable Claude Code policy and tool-permission evidence",
		"supply explicit current Claude Code runtime evidence for every included resource",
	},
}

func TestIssue1007CurrentPositiveControlledCheckSatisfiesRequireUsable(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		t.Run(surface, func(t *testing.T) {
			host := newIssue1007Host(t, testsupport.CapabilityRich("issue1007-"+surface))
			host.mustRun(t, "activate", host.packID, "--surface", surface, "--resource", "skill:helper", "--yes")
			status, before := host.run(t, "status", host.packID, "--surface", surface, "--require", "usable", "--json")
			if status == 0 {
				t.Fatalf("status --require usable passed without controlled-check evidence:\n%s", before)
			}
			host.mustRun(t, "check", host.packID, "--surface", surface, "--result", "positive")
			out := host.mustRun(t, "status", host.packID, "--surface", surface, "--require", "usable", "--json")
			assertStructuredOutput(t, issue1007Repository(t), "pack-status.schema.json", out)
			for _, want := range []string{`"authorized":"true"`, `"usable":"true"`, `"satisfied":true`, `"reason":"authorization-inferred"`, `"controlled-check:`} {
				if !strings.Contains(out, want) {
					t.Fatalf("status omitted %s:\n%s", want, out)
				}
			}
			// The check supplies the evidence these pending actions ask for.
			for _, action := range issue1007EvidenceActions[surface] {
				if !strings.Contains(before, action) || strings.Contains(out, action) {
					t.Fatalf("pending action %q before the check:\n%s\nafter the check:\n%s", action, before, out)
				}
			}
			text := host.mustRun(t, "status", host.packID, "--surface", surface, "--require", "usable")
			if !strings.Contains(text, "configured=true, authorized=true, usable=true") {
				t.Fatalf("text status:\n%s", text)
			}
		})
	}
}

func TestIssue1007NegativeOrStaleControlledCheckStillFailsRequireUsable(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		t.Run(surface+"/negative", func(t *testing.T) {
			host := newIssue1007Host(t, testsupport.CapabilityRich("issue1007-negative-"+surface))
			host.mustRun(t, "activate", host.packID, "--surface", surface, "--resource", "skill:helper", "--yes")
			host.mustRun(t, "check", host.packID, "--surface", surface, "--result", "negative")
			status, out := host.run(t, "status", host.packID, "--surface", surface, "--require", "usable", "--json")
			if status == 0 || !strings.Contains(out, `"authorized":"unknown"`) || !strings.Contains(out, `"reason":"authorization-unobservable"`) || !strings.Contains(out, `"usable":"false"`) {
				t.Fatalf("negative evidence: status=%d\n%s", status, out)
			}
			for _, action := range issue1007EvidenceActions[surface] {
				if !strings.Contains(out, action) {
					t.Fatalf("negative evidence dropped pending action %q:\n%s", action, out)
				}
			}
		})
		t.Run(surface+"/stale", func(t *testing.T) {
			host := newIssue1007Host(t, testsupport.CapabilityRich("issue1007-stale-"+surface))
			host.mustRun(t, "activate", host.packID, "--surface", surface, "--resource", "skill:helper", "--yes")
			host.mustRun(t, "check", host.packID, "--surface", surface, "--result", "positive")
			// Widening the selection changes the validity identity of the evidence.
			host.mustRun(t, "activate", host.packID, "--surface", surface, "--resource", "skill:workflow", "--yes")
			status, out := host.run(t, "status", host.packID, "--surface", surface, "--require", "usable", "--json")
			if status == 0 || !strings.Contains(out, `"authorized":"unknown"`) || !strings.Contains(out, `"reason":"runtime-check-stale"`) {
				t.Fatalf("stale evidence: status=%d\n%s", status, out)
			}
		})
	}
}

func TestIssue1007ProjectPositiveControlledCheckSatisfiesRequireUsable(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		t.Run(surface, func(t *testing.T) {
			host := newIssue1007Host(t, testsupport.PortableAllSurfaces("issue1007-project-"+surface))
			host.mustRun(t, "install", host.packID, "--surface", surface, "--resource", "instruction:guidance", "--yes")
			if status, out := host.run(t, "status", host.packID, "--surface", surface, "--project", "--require", "usable"); status == 0 {
				t.Fatalf("project status --require usable passed without controlled-check evidence:\n%s", out)
			}
			host.mustRun(t, "check", host.packID, "--surface", surface, "--project", "--result", "positive")
			out := host.mustRun(t, "status", host.packID, "--surface", surface, "--project", "--require", "usable", "--json")
			if !strings.Contains(out, `"authorized":"true"`) || !strings.Contains(out, `"reason":"authorization-inferred"`) {
				t.Fatalf("project status:\n%s", out)
			}
		})
	}
}
