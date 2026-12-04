package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue855NonContentReconciliationSchedulesAndVerifiesAdapterAction(t *testing.T) {
	target := "/tmp/issue855-guide"
	p := pack.Pack{ID: "issue855", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceClaude}, Resources: []pack.Resource{{
		Kind: "skill", ID: "guide", Source: "guide", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "guide"}},
	}}}
	intent := receipt.ActivationIntent{PackID: p.ID, Version: "1.0.0", Surface: pack.SurfaceClaude, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}
	state := receipt.ActivationState{
		Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true,
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:" + target, ProjectionID: "skill:guide", Target: target, Fingerprint: "same-tree",
			PackID: p.ID, Surface: pack.SurfaceClaude,
		}},
	}
	projection := ObservedProjection{
		ID: "skill:guide", ProjectionKey: "path:" + target, Exists: true, ObservedFingerprint: "same-tree", DesiredFingerprint: "same-tree", NeedsReconciliation: true,
		Action: ProjectionAction{ID: "skill:guide", Kind: "test-link", Target: target, ProjectionKey: "path:" + target, Source: "/snapshot-b/guide", Description: "retarget guide"},
	}
	converged := projection
	converged.NeedsReconciliation = false
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{
		{Revision: "source-a", Projections: []ObservedProjection{projection}},
		{Revision: "source-a", Projections: []ObservedProjection{projection}},
		{Revision: "source-b", Projections: []ObservedProjection{converged}},
	}}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceClaude: adapter}}

	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: p.ID, Surface: pack.SurfaceClaude})
	if err != nil {
		t.Fatal(err)
	}
	if plan.NoOp() || len(plan.Phases()) != 1 || len(plan.Phases()[0].Actions) != 1 {
		t.Fatalf("non-content reconciliation was not actionable: disposition=%s phases=%+v", plan.Disposition(), plan.Phases())
	}
	result, err := Apply(context.Background(), deps, ApplyRequest{
		Plan: plan, Approvals: []Consent{plan.Approve(ConsentReversibleLocal)},
	})
	if err != nil || !result.Verified {
		t.Fatalf("Apply = %#v, %v", result, err)
	}
	if len(adapter.applied) != 1 || len(adapter.applied[0]) != 1 {
		t.Fatalf("adapter actions = %+v", adapter.applied)
	}
	if len(store.saves) != 1 || len(store.saves[0].Ownership) != 1 || store.saves[0].Ownership[0].Fingerprint != "same-tree" {
		t.Fatalf("content receipt changed during identity handoff: %+v", store.saves)
	}
}

func TestIssue855NonContentReconciliationMustClearDuringVerification(t *testing.T) {
	target := "/tmp/issue855-stale-guide"
	p := pack.Pack{ID: "issue855-stale", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceClaude}, Resources: []pack.Resource{{
		Kind: "skill", ID: "guide", Source: "guide", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "guide"}},
	}}}
	intent := receipt.ActivationIntent{PackID: p.ID, Version: "1.0.0", Surface: pack.SurfaceClaude, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}
	state := receipt.ActivationState{
		Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true,
		Ownership: []receipt.ProjectionOwnership{{ID: "path:" + target, ProjectionID: "skill:guide", Target: target, Fingerprint: "same-tree", PackID: p.ID, Surface: pack.SurfaceClaude}},
	}
	projection := ObservedProjection{
		ID: "skill:guide", ProjectionKey: "path:" + target, Exists: true, ObservedFingerprint: "same-tree", DesiredFingerprint: "same-tree", NeedsReconciliation: true,
		Action: ProjectionAction{ID: "skill:guide", Kind: "test-link", Target: target, ProjectionKey: "path:" + target, Source: "/snapshot-b/guide", Description: "retarget guide"},
	}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{{Revision: "source-a", Projections: []ObservedProjection{projection}}}}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceClaude: adapter}}
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: p.ID, Surface: pack.SurfaceClaude})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Apply(context.Background(), deps, ApplyRequest{
		Plan: plan, Approvals: []Consent{plan.Approve(ConsentReversibleLocal)},
	})
	if !errors.Is(err, ErrVerificationFailed) || !strings.Contains(err.Error(), "adapter reconciliation still pending") {
		t.Fatalf("uncleared reconciliation fact passed verification: %v", err)
	}
	if len(store.saves) != 0 {
		t.Fatal("failed reconciliation advanced the receipt")
	}
}

func TestIssue855NonContentReconciliationIsReportedAsOwnedDrift(t *testing.T) {
	target := "/tmp/issue855-status-guide"
	p := pack.Pack{ID: "issue855-status", Version: "2.0.0"}
	projection := ObservedProjection{
		ID: "skill:guide", ProjectionKey: "path:" + target, Exists: true,
		ObservedFingerprint: "same-tree", DesiredFingerprint: "same-tree", NeedsReconciliation: true,
		Action: ProjectionAction{ID: "skill:guide", Target: target, ProjectionKey: "path:" + target},
	}
	owners := []receipt.ProjectionOwnership{{
		ID: "path:" + target, ProjectionID: projection.ID, Target: target, Fingerprint: "same-tree",
		PackID: p.ID, Surface: pack.SurfaceClaude,
	}}
	projections, summary := deriveProjectionStatus(p.ID, []ObservedProjection{projection}, owners, composition{requested: p, surface: pack.SurfaceClaude})
	if len(projections) != 1 || projections[0].Health != readiness.ProjectionDrifted || projections[0].Owner != "packy" || summary.Drifted != 1 || summary.Verified != 0 {
		t.Fatalf("status treated pending identity reconciliation as converged: projections=%+v summary=%+v", projections, summary)
	}
}
