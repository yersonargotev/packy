package packactivation_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

const packID = "slice"

var observedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

type workstation struct {
	receipts *capabilitypack.MemoryActivationStore
	skills   string
	roles    string
}

func newWorkstation(t *testing.T) workstation {
	t.Helper()
	return workstation{receipts: capabilitypack.NewMemoryActivationStore(), skills: filepath.Join(t.TempDir(), "skills"), roles: filepath.Join(t.TempDir(), "roles")}
}

func (w workstation) deps(t *testing.T, fixture testsupport.Fixture) packactivation.Deps {
	t.Helper()
	bundle := t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	return packactivation.Deps{
		Catalog: catalog, Receipts: w.receipts, Clock: func() time.Time { return observedAt },
		Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(bundle, w.skills, w.roles, "")},
	}
}

func (w workstation) intent(t *testing.T) capabilitypack.ActivationIntent {
	t.Helper()
	state, err := w.receipts.LoadSnapshot(context.Background(), capabilitypack.SurfaceAgents)
	if err != nil {
		t.Fatal(err)
	}
	for _, intent := range state.Intents {
		if intent.PackID == packID {
			return intent
		}
	}
	return capabilitypack.ActivationIntent{}
}

func requiredPhases(plan capabilitypack.ReconciliationPlan) []capabilitypack.ConsentKind {
	required := []capabilitypack.ConsentKind{}
	for _, phase := range plan.Phases() {
		if phase.ApprovalRequired {
			required = append(required, phase.Kind)
		}
	}
	return required
}

func apply(t *testing.T, deps packactivation.Deps, plan capabilitypack.ReconciliationPlan) capabilitypack.ApplyResult {
	t.Helper()
	consent, err := packactivation.Approve(plan, requiredPhases(plan))
	if err != nil {
		t.Fatal(err)
	}
	result, err := packactivation.Apply(context.Background(), deps, plan, consent)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified {
		t.Fatalf("Apply was not verified: %#v", result)
	}
	return result
}

func activate(t *testing.T, deps packactivation.Deps) capabilitypack.ApplyResult {
	t.Helper()
	plan, err := packactivation.Preview(context.Background(), deps, capabilitypack.ActivationRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	return apply(t, deps, plan)
}

func TestActivateRecordsTheInstalledPackReceiptAndConverges(t *testing.T) {
	w := newWorkstation(t)
	deps := w.deps(t, testsupport.SkillVariants(packID))

	result := activate(t, deps)

	if result.Projections == 0 {
		t.Fatalf("activation owns no projections: %#v", result)
	}
	for _, condition := range result.Conditions {
		if condition.Freshness.ObservedAt != observedAt.Format(time.RFC3339) {
			t.Fatalf("condition %s observed at %s, not the injected clock", condition.Type, condition.Freshness.ObservedAt)
		}
	}
	if len(result.Conditions) == 0 {
		t.Fatal("verified activation reports no readiness conditions")
	}
	if intent := w.intent(t); !intent.Active || intent.Version != "1.0.0" {
		t.Fatalf("installed Pack receipt = %#v", intent)
	}
	again, err := packactivation.Preview(context.Background(), deps, capabilitypack.ActivationRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if !again.NoOp() {
		t.Fatalf("activated Pack previews another change: disposition=%s", again.Disposition())
	}
}

func TestApplyRefusesConsentToADifferentSetOfPhases(t *testing.T) {
	w := newWorkstation(t)
	deps := w.deps(t, testsupport.SkillVariants(packID))
	plan, err := packactivation.Preview(context.Background(), deps, capabilitypack.ActivationRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if len(requiredPhases(plan)) == 0 {
		t.Fatal("activation requires no approval")
	}

	if _, err := packactivation.Approve(plan, nil); err == nil {
		t.Fatal("consent without the required phases was recorded")
	}
	if _, err := packactivation.Apply(context.Background(), deps, plan, packactivation.Consent{}); !errors.Is(err, capabilitypack.ErrApprovalMismatch) {
		t.Fatalf("Apply without consent: err=%v", err)
	}
	if intent := w.intent(t); intent.PackID != "" {
		t.Fatalf("Apply without consent recorded a receipt: %#v", intent)
	}
	if entries, _ := os.ReadDir(w.skills); len(entries) != 0 {
		t.Fatalf("Apply without consent projected %d skills", len(entries))
	}
}

func TestUpdateMovesTheReceiptToTheCatalogCurrentVersion(t *testing.T) {
	w := newWorkstation(t)
	fixture := testsupport.SkillVariants(packID)
	activate(t, w.deps(t, fixture))
	deps := w.deps(t, fixture.WithVersion("2.0.0"))

	plan, err := packactivation.PreviewUpdate(context.Background(), deps, capabilitypack.UpdateRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if plan.OldVersion() != "1.0.0" || plan.Pack().Version != "2.0.0" {
		t.Fatalf("update plan %s -> %s", plan.OldVersion(), plan.Pack().Version)
	}
	apply(t, deps, plan)

	if intent := w.intent(t); !intent.Active || intent.Version != "2.0.0" {
		t.Fatalf("installed Pack receipt after update = %#v", intent)
	}
}

func TestDeactivateRemovesTheProjectionsAndTheReceipt(t *testing.T) {
	w := newWorkstation(t)
	deps := w.deps(t, testsupport.SkillVariants(packID))
	activated := activate(t, deps)

	plan, err := packactivation.PreviewDeactivate(context.Background(), deps, capabilitypack.DeactivationRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	result := apply(t, deps, plan)

	if result.RemovedProjections != activated.Projections {
		t.Fatalf("deactivation removed %d projections, activation owned %d", result.RemovedProjections, activated.Projections)
	}
	if intent := w.intent(t); intent.Active {
		t.Fatalf("installed Pack receipt after deactivation = %#v", intent)
	}
	if entries, _ := os.ReadDir(w.skills); len(entries) != 0 {
		t.Fatalf("deactivation left %d skills", len(entries))
	}
}
