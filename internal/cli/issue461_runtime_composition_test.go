package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue461ProjectRuntimeCompositionUsesOneHumanAndStructuredVocabulary(t *testing.T) {
	effect := lifecycle.ProjectRuntimeEffectStatus{
		Category: receipt.ProjectActivationTrust, Resource: pack.ResourceIdentity{Kind: "agent", ID: "reviewer"}, Detail: "reviewed-agent-trust",
		Coverage: lifecycle.ProjectRuntimeCoverageInheritedGlobal, GlobalVersion: "1.0.0",
	}
	status := lifecycle.ProjectStatusReport{ProjectRoot: "<project-root>", Packs: []lifecycle.ProjectPackStatus{{
		Pack: lifecycle.ProjectManifestPack{ID: "runtime-pack", Version: "1.0.0"}, Surface: pack.SurfaceAgents,
		Installation: lifecycle.ProjectInstallationInstalled, Runtime: lifecycle.ProjectRuntimeInheritedGlobal, RuntimeRequired: true,
		Readiness: readiness.ReadinessStatus{Configured: readiness.ReadinessTrue, Authorized: readiness.ReadinessUnknown, Usable: readiness.ReadinessUnknown}, Conditions: []readiness.ReadinessCondition{},
		RuntimeEffects: []lifecycle.ProjectRuntimeEffectStatus{effect}, Projections: []lifecycle.ProjectProjectionStatus{}, Blockers: []lifecycle.ProjectInstallBlocker{}, PendingHumanActions: []string{}, Evidence: []string{},
	}}}
	var human bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&human)
	if err := renderProjectStatus(cmd, status); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Runtime activation: inherited-global", "coverage=inherited-global", "global_version=1.0.0"} {
		if !strings.Contains(human.String(), want) {
			t.Fatalf("human status omitted %q:\n%s", want, human.String())
		}
	}
	encoded, err := json.Marshal(newProjectStatusReport(status))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"schema_version":6`, `"runtime":"inherited-global"`, `"coverage":"inherited-global"`, `"global_version":"1.0.0"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("structured status omitted %q: %s", want, encoded)
		}
	}
}
