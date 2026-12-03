package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue1082Fixture(t *testing.T) (syntheticCLIFixture, string) {
	t.Helper()
	alpha := testsupport.CapabilityRich("alpha")
	return newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha), alpha.ID()
}

func issue1082Status(t *testing.T, opts app.Options, packID string) (capabilitypack.JSONStatusEntry, string, []string) {
	t.Helper()
	out := issue990Run(t, opts, "status", packID, "--surface", "claude", "--json")
	if err := validateStructuredOutput(t, issue1082RepositoryRoot(t), "pack-status.schema.json", []byte(out)); err != nil {
		t.Fatalf("status does not validate: %v\n%s", err, out)
	}
	var report capabilitypack.JSONStatusReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Entries) != 1 {
		t.Fatalf("status report: %v\n%s", err, out)
	}
	text := issue990Run(t, opts, "status", packID, "--surface", "claude")
	var projections []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "Projection: ") {
			projections = append(projections, line)
		}
	}
	return report.Entries[0], text, projections
}

func issue1082RepositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func issue1082RequireLine(t *testing.T, text, want string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if line == want {
			return
		}
	}
	t.Fatalf("output lacks line %q:\n%s", want, text)
}

func TestIssue1082InactivePackStatusExpectsNoProjections(t *testing.T) {
	fixture, packID := issue1082Fixture(t)
	opts := fixture.options
	issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")
	issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--yes")

	entry, text, projections := issue1082Status(t, opts, packID)
	if entry.LifecycleState != capabilitypack.PackLifecycleInactiveClean || entry.Projections != (capabilitypack.JSONProjectionSummary{}) || len(entry.ProjectionDetails) != 0 || len(entry.Blockers) != 0 {
		t.Fatalf("inactive status = state %s summary %+v details %+v blockers %v", entry.LifecycleState, entry.Projections, entry.ProjectionDetails, entry.Blockers)
	}
	if len(projections) != 0 {
		t.Fatalf("inactive status prints projections %v:\n%s", projections, text)
	}
	issue1082RequireLine(t, text, "Projections: 0 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
}

func TestIssue1082ActivePackStatusReportsMissingProjection(t *testing.T) {
	fixture, packID := issue1082Fixture(t)
	opts := fixture.options
	issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")

	entry, text, projections := issue1082Status(t, opts, packID)
	if entry.Projections != (capabilitypack.JSONProjectionSummary{Verified: 4}) || len(projections) != 0 {
		t.Fatalf("active status = summary %+v projections %v:\n%s", entry.Projections, projections, text)
	}
	issue1082RequireLine(t, text, "Projections: 4 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")

	if err := os.Remove(filepath.Join(fixture.home, ".claude", "skills", "helper")); err != nil {
		t.Fatal(err)
	}
	entry, text, projections = issue1082Status(t, opts, packID)
	if entry.Projections != (capabilitypack.JSONProjectionSummary{Verified: 3, Missing: 1}) || !reflect.DeepEqual(entry.Blockers, []string{"skill:helper is missing"}) {
		t.Fatalf("active status with a missing projection = summary %+v blockers %v", entry.Projections, entry.Blockers)
	}
	if len(projections) != 1 {
		t.Fatalf("active status projections = %v:\n%s", projections, text)
	}
	if fields := strings.Fields(projections[0]); len(fields) < 5 || fields[1] != "skill:helper" || fields[4] != "health=missing" {
		t.Fatalf("active status projection = %q", projections[0])
	}
	issue1082RequireLine(t, text, "Projections: 3 verified; 0 drifted; 0 ambiguous; 1 missing; 0 unmanaged")
}

func TestIssue1082ConvergedDeactivationWritesShortNoOp(t *testing.T) {
	fixture, packID := issue1082Fixture(t)
	opts := fixture.options
	issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")
	issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--yes")

	out := issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--json")
	if err := validateStructuredOutput(t, issue1082RepositoryRoot(t), "pack-lifecycle.schema.json", []byte(out)); err != nil {
		t.Fatalf("no-op report does not validate: %v\n%s", err, out)
	}
	if len(out) >= 2048 {
		t.Fatalf("no-op report is %d bytes:\n%s", len(out), out)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(out), &fields); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	planID, _ := fields["plan_id"].(string)
	want := map[string]any{"schema_version": float64(17), "report": "pack-lifecycle-apply", "status": "no-op", "operation": "deactivate", "pack": packID, "pack_version": "1.0.0", "surface": "claude", "plan_id": planID}
	if planID == "" || !reflect.DeepEqual(fields, want) {
		t.Fatalf("no-op report = %v; want %v", fields, want)
	}

	var preview capabilitypack.JSONLifecyclePlan
	dryRun := issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--dry-run", "--json")
	if err := json.Unmarshal([]byte(dryRun), &preview); err != nil || preview.Report != "pack-lifecycle-preview" || !preview.DryRun || preview.PlanID != planID {
		t.Fatalf("converged deactivation dry run = %v\n%s", err, dryRun)
	}

	if text := issue990Run(t, opts, "deactivate", packID, "--surface", "claude"); text != packID+" 1.0.0 on claude is already inactive; no changes\n" {
		t.Fatalf("converged deactivation text = %q", text)
	}
}

func TestIssue1082DeactivationPendingHumanActionsFollowRemainingProjections(t *testing.T) {
	fixture, packID := issue1082Fixture(t)
	opts := fixture.options
	apply := func(args ...string) capabilitypack.JSONApplyResult {
		t.Helper()
		out := issue990Run(t, opts, append(args, "--surface", "claude", "--yes", "--json")...)
		var result capabilitypack.JSONApplyResult
		if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Verified {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return result
	}
	activated := apply("activate", packID)
	if len(activated.PendingHumanActions) == 0 {
		t.Fatal("activation reports no pending human actions to carry")
	}

	partial := apply("deactivate", packID, "--resource", "skill:workflow")
	if partial.Projections != 3 || !reflect.DeepEqual(partial.PendingHumanActions, activated.PendingHumanActions) {
		t.Fatalf("partial deactivation = %d projections, pending %v; want 3 and %v", partial.Projections, partial.PendingHumanActions, activated.PendingHumanActions)
	}

	full := apply("deactivate", packID)
	if full.Projections != 0 || len(full.PendingHumanActions) != 0 {
		t.Fatalf("full deactivation = %d projections, pending %v", full.Projections, full.PendingHumanActions)
	}
}

func TestIssue1082FullDeactivationTextListsNoPendingHumanActions(t *testing.T) {
	fixture, packID := issue1082Fixture(t)
	opts := fixture.options
	issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")
	out := issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--yes")
	for _, line := range strings.Split(out, "\n") {
		if line == "Pending human actions:" {
			t.Fatalf("full deactivation lists pending human actions:\n%s", out)
		}
	}
	issue1082RequireLine(t, out, "Deactivated "+packID+" 1.0.0 on claude: 4 projections removed")
}

func TestIssue1082GlobalDeactivationRemovesDirectoriesItLeavesEmpty(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		fixture, packID := issue1082Fixture(t)
		opts := fixture.options
		host := filepath.Join(fixture.home, ".claude")
		issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")
		issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--yes")
		issue990RequireAbsent(t, filepath.Join(host, "skills"))
		issue990RequireAbsent(t, filepath.Join(host, "agents"))
		if info, err := os.Stat(host); err != nil || !info.IsDir() {
			t.Fatalf("host home %s was not preserved: %v", host, err)
		}
	})
	t.Run("claude with other skills", func(t *testing.T) {
		fixture, packID := issue1082Fixture(t)
		opts := fixture.options
		skills := filepath.Join(fixture.home, ".claude", "skills")
		mine := filepath.Join(skills, "mine", "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mine, []byte("---\nname: mine\ndescription: Mine.\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		issue990Run(t, opts, "activate", packID, "--surface", "claude", "--yes")
		issue990Run(t, opts, "deactivate", packID, "--surface", "claude", "--yes")
		issue990RequireOnlyEntries(t, skills, "mine")
		if data, err := os.ReadFile(mine); err != nil || string(data) != "---\nname: mine\ndescription: Mine.\n---\n" {
			t.Fatalf("pre-existing skill changed: %q %v", data, err)
		}
	})
	t.Run("agents", func(t *testing.T) {
		fixture, packID := issue1082Fixture(t)
		opts := fixture.options
		host := filepath.Join(fixture.home, ".agents")
		issue990Run(t, opts, "activate", packID, "--surface", "agents", "--resource", "skill:workflow", "--yes")
		issue990Run(t, opts, "deactivate", packID, "--surface", "agents", "--yes")
		issue990RequireAbsent(t, filepath.Join(host, "skills"))
		if info, err := os.Stat(host); err != nil || !info.IsDir() {
			t.Fatalf("host home %s was not preserved: %v", host, err)
		}
	})
}
