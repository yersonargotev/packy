package projectactivation_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectactivation"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/toolbin"
)

const packID = "slice"

var observedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

// installed returns the dependencies of personal activation for a project
// whose Project Pack contract, kept in memory, installs fixture on Agents.
func installed(t *testing.T, fixture testsupport.Fixture) (projectactivation.Deps, projectactivation.Request) {
	t.Helper()
	ctx := context.Background()
	bundle, root, packyHome := t.TempDir(), t.TempDir(), t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(ctx, bundle)
	if err != nil {
		t.Fatal(err)
	}
	adapters := map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), ""),
	}
	clock := func() time.Time { return observedAt }
	contract := projectcontract.NewMemory(root)
	install := projectinstall.Deps{Catalog: catalog, Contract: contract, Clock: clock, PackyHome: packyHome, Adapters: adapters}
	plan, err := projectinstall.Preview(ctx, install, projectinstall.InstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: root, Selection: capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectinstall.Apply(ctx, install, plan, projectinstall.Approve(plan, false)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "packy.json")); !os.IsNotExist(err) {
		t.Fatalf("the project contract reached the disk: %v", err)
	}
	tools := toolbin.NewPATHResolver(func(string) (string, error) { return "", errors.New("not found") })
	deps := projectactivation.Deps{
		Catalog: catalog, Contract: contract, Receipts: capabilitypack.NewMemoryActivationStore(), Tools: tools,
		Clock: clock, PackyHome: packyHome, Adapters: adapters,
	}
	return deps, projectactivation.Request{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: root}
}

func categories(plan capabilitypack.JSONProjectActivationPreview) []capabilitypack.ProjectActivationCategory {
	kinds := []capabilitypack.ProjectActivationCategory{}
	for _, category := range plan.Categories {
		kinds = append(kinds, category.Kind)
	}
	return kinds
}

func preview(t *testing.T, deps projectactivation.Deps, request projectactivation.Request) capabilitypack.JSONProjectActivationPreview {
	t.Helper()
	plan, err := projectactivation.Preview(context.Background(), deps, request)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func activate(t *testing.T, deps projectactivation.Deps, plan capabilitypack.JSONProjectActivationPreview) error {
	t.Helper()
	consent, err := projectactivation.Approve(plan, categories(plan))
	if err != nil {
		t.Fatal(err)
	}
	_, err = projectactivation.Apply(context.Background(), deps, plan, consent)
	return err
}

func TestActivationAppliesTheApprovedPlanAndThenConverges(t *testing.T) {
	deps, request := installed(t, testsupport.ExternalTool(packID))
	plan := preview(t, deps, request)
	if plan.Disposition != capabilitypack.ProjectActivationPreviewable || !plan.RuntimeRequired {
		t.Fatalf("preview = %s (runtime required %t); want a previewable activation", plan.Disposition, plan.RuntimeRequired)
	}
	if got := categories(plan); len(got) != 1 || got[0] != capabilitypack.ProjectActivationExternalRequirements {
		t.Fatalf("disclosed categories = %v; want external requirements", got)
	}
	consent, err := projectactivation.Approve(plan, categories(plan))
	if err != nil {
		t.Fatal(err)
	}
	result, err := projectactivation.Apply(context.Background(), deps, plan, consent)
	if err != nil {
		t.Fatal(err)
	}
	if result.Digest != plan.Digest || result.Readiness.Configured != capabilitypack.ReadinessTrue {
		t.Fatalf("apply = %+v; want the plan digest and configured readiness", result)
	}
	if again := preview(t, deps, request); again.Disposition != capabilitypack.ProjectActivationConverged {
		t.Fatalf("preview after apply = %s; want converged", again.Disposition)
	}
}

func TestApproveRefusesConsentThatDoesNotNameEveryDisclosedCategory(t *testing.T) {
	deps, request := installed(t, testsupport.ExternalTool(packID))
	plan := preview(t, deps, request)
	for _, approved := range [][]capabilitypack.ProjectActivationCategory{nil, {capabilitypack.ProjectActivationTrust}, {capabilitypack.ProjectActivationExternalRequirements, capabilitypack.ProjectActivationTrust}} {
		if _, err := projectactivation.Approve(plan, approved); err == nil {
			t.Fatalf("Approve(%v) succeeded; want a refusal", approved)
		}
	}
	if again := preview(t, deps, request); again.Disposition != capabilitypack.ProjectActivationPreviewable {
		t.Fatalf("preview after refused consent = %s; want previewable", again.Disposition)
	}
}

func TestApplyRefusesAPlanThePersonalStateNoLongerMatches(t *testing.T) {
	deps, request := installed(t, testsupport.ExternalTool(packID))
	plan := preview(t, deps, request)
	if err := activate(t, deps, plan); err != nil {
		t.Fatal(err)
	}
	if err := activate(t, deps, plan); failurecode.Of(err) != failurecode.PlanStale {
		t.Fatalf("second apply of one plan = %v; want a stale plan", err)
	}
}

func TestActivationOfADeclarativePackIsNotRequired(t *testing.T) {
	deps, request := installed(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	plan := preview(t, deps, request)
	if plan.Disposition != capabilitypack.ProjectActivationNotRequired || plan.RuntimeRequired {
		t.Fatalf("preview = %s (runtime required %t); want not required", plan.Disposition, plan.RuntimeRequired)
	}
	if err := activate(t, deps, plan); err == nil {
		t.Fatal("apply of a not-required activation succeeded; want a refusal")
	}
}

func TestDeactivationRemovesTheApprovedActivation(t *testing.T) {
	deps, request := installed(t, testsupport.ExternalTool(packID))
	if err := activate(t, deps, preview(t, deps, request)); err != nil {
		t.Fatal(err)
	}
	plan, err := projectactivation.PreviewDeactivate(context.Background(), deps, request)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Disposition != capabilitypack.ProjectDeactivationPreviewable {
		t.Fatalf("deactivation preview = %s; want previewable", plan.Disposition)
	}
	if _, err := projectactivation.ApplyDeactivate(context.Background(), deps, plan, projectactivation.ApproveDeactivate(plan)); err != nil {
		t.Fatal(err)
	}
	again, err := projectactivation.PreviewDeactivate(context.Background(), deps, request)
	if err != nil || again.Disposition != capabilitypack.ProjectDeactivationConverged {
		t.Fatalf("deactivation preview after apply = %s, %v; want converged", again.Disposition, err)
	}
	if activation := preview(t, deps, request); activation.Disposition != capabilitypack.ProjectActivationPreviewable {
		t.Fatalf("activation preview after deactivation = %s; want previewable", activation.Disposition)
	}
}

func TestDeactivationRefusesConsentToAnotherPlan(t *testing.T) {
	deps, request := installed(t, testsupport.ExternalTool(packID))
	unrelated, err := projectactivation.PreviewDeactivate(context.Background(), deps, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := activate(t, deps, preview(t, deps, request)); err != nil {
		t.Fatal(err)
	}
	plan, err := projectactivation.PreviewDeactivate(context.Background(), deps, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectactivation.ApplyDeactivate(context.Background(), deps, plan, projectactivation.ApproveDeactivate(unrelated)); err == nil {
		t.Fatal("deactivation with consent to another plan succeeded; want a refusal")
	}
	if _, err := projectactivation.ApplyDeactivateAfterUninstall(context.Background(), deps, plan, projectactivation.ApproveDeactivate(unrelated)); err == nil {
		t.Fatal("deactivation after uninstall with consent to another plan succeeded; want a refusal")
	}
	if activation := preview(t, deps, request); activation.Disposition != capabilitypack.ProjectActivationConverged {
		t.Fatalf("activation after refused deactivation = %s; want still converged", activation.Disposition)
	}
}
