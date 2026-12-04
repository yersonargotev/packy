package lifecycle

import (
	"context"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue761NoOpApplyReportsSelectedPackProjectionCount(t *testing.T) {
	p := pack.Pack{
		ID: "issue761-no-op", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{{
			Kind: "skill", ID: "guide", Source: "guide", Description: "Synthetic guide",
			Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{},
		}},
		Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	explicit := true
	intent := receipt.ActivationIntent{
		PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1,
		Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
		Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}, Explicit: &explicit,
	}
	state := receipt.ActivationState{
		SchemaVersion: 3, Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true,
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:/tmp/issue761-guide", ProjectionID: "skill:guide", Target: "/tmp/issue761-guide", Fingerprint: "exact",
			PackID: p.ID, Surface: pack.SurfaceAgents,
		}},
	}
	observation := SurfaceInspection{Revision: "agents-v1", Projections: []ObservedProjection{{
		ID: "skill:guide", ProjectionKey: "path:/tmp/issue761-guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact",
		Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/issue761-guide", ProjectionKey: "path:/tmp/issue761-guide"},
	}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}

	plan, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NoOp() {
		t.Fatalf("converged activation plan = %s, want no-op", plan.Disposition())
	}
	result, err := Apply(context.Background(), deps, ApplyRequest{Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || result.Projections != 1 {
		t.Fatalf("no-op Apply result = %#v, want one selected-Pack projection", result)
	}
	if len(store.saves) != 0 || len(adapter.applied) != 0 {
		t.Fatalf("no-op Apply mutated state: saves=%d applications=%d", len(store.saves), len(adapter.applied))
	}
}
