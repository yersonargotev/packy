package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func TestStaleGlobalActivationReportsBlockedCompatibilityInItsJSONFailure(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("stale-json")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	terminal.onApprove = func() {
		target := filepath.Join(fixture.home, ".agents", "skills", "guide")
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		_ = os.WriteFile(target, []byte("concurrent change\n"), 0o600)
	}

	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.ID(), "--surface", "agents", "--json")
	if err == nil {
		t.Fatalf("stale activation succeeded:\n%s", out)
	}
	var failure lifecycleFailureReport
	if err := json.Unmarshal([]byte(out), &failure); err != nil {
		t.Fatalf("failure document: %v\n%s", err, out)
	}
	if failure.Report != "pack-lifecycle-failure" || failure.Stage != "apply" || failure.Error.Code != failurecode.PlanStale || failure.Plan == nil {
		t.Fatalf("failure = %#v", failure)
	}
	if failure.Plan.Contract.Compatibility != capabilitypack.CompatibilityBlocked {
		t.Fatalf("stale plan compatibility = %q, want blocked", failure.Plan.Contract.Compatibility)
	}
}
