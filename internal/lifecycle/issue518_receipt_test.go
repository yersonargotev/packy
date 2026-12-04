package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue518FailedApplicationDoesNotReplaceInstalledReceipt(t *testing.T) {
	ctx := context.Background()
	target := filepath.Join(t.TempDir(), "guide.md")
	store := receipt.NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	explicit := true
	state := receipt.ActivationState{
		Intent: receipt.ActivationIntent{
			PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1,
			Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
			Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}, Explicit: &explicit,
		},
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:" + target, ProjectionID: "skill:guide", Target: target, Fingerprint: "old",
			PackID: "app", Surface: pack.SurfaceAgents,
		}},
	}
	state.Intents = []receipt.ActivationIntent{state.Intent}
	if _, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, state); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}

	observation := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{
		ID: "skill:guide", Exists: true, ObservedFingerprint: "old", DesiredFingerprint: "new", AdapterProvenance: "test-adapter/v1",
		Action: ProjectionAction{ID: "skill:guide", Target: target, Content: "new", Description: "write guide", AdapterProvenance: "test-adapter/v1"},
	}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation, observation}, applyErr: errors.New("disk full")}
	p := pack.Pack{ID: "app", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
	plan, err := PreviewUpdate(ctx, deps, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Apply(ctx, deps, ApplyRequest{Plan: plan, Approvals: []Consent{plan.Approve(ConsentReversibleLocal)}})
	if err == nil {
		t.Fatal("failed application unexpectedly succeeded")
	}
	after, readErr := os.ReadFile(store.Path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(after) != string(before) {
		t.Fatalf("failed application replaced installed receipt\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestIssue518UpdateRetiresOnlyRequestedPackProjectionMissingFromCurrentPack(t *testing.T) {
	oldTarget := filepath.Join(t.TempDir(), "old-guide")
	newTarget := filepath.Join(t.TempDir(), "new-guide")
	otherTarget := filepath.Join(t.TempDir(), "other-guide")
	intent := receipt.ActivationIntent{
		PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1,
		Selection: pack.ResourceSelection{Mode: pack.SelectionAll},
	}
	state := receipt.ActivationState{
		Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true,
		Ownership: []receipt.ProjectionOwnership{
			{
				ID: "path:" + oldTarget, ProjectionID: "skill:old-guide", Target: oldTarget, Fingerprint: "old-digest",
				PackID: "app", Surface: pack.SurfaceAgents,
			},
			{
				ID: "path:" + otherTarget, ProjectionID: "skill:other-guide", Target: otherTarget, Fingerprint: "other-digest",
				PackID: "other", Surface: pack.SurfaceAgents,
			},
		},
	}
	p := pack.Pack{
		ID: "app", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{{Kind: "skill", ID: "new-guide", Source: "new-guide", Bindings: testCapabilityBindings("new-guide")}},
	}
	adapter := &fakeSurfaceAdapter{inspect: func(transition SurfaceTransition) SurfaceInspection {
		projections := []ObservedProjection{{
			ID: "skill:new-guide", ObservedFingerprint: "missing", DesiredFingerprint: "new-digest",
			Action: ProjectionAction{ID: "skill:new-guide", Target: newTarget, Description: "install new guide"},
		}}
		for _, owner := range transition.ResidualOwnership {
			if owner.ID != "skill:old-guide" {
				continue
			}
			projections = append(projections, RemovalCandidate(ObservedProjection{
				ID: owner.ID, Exists: true, ObservedFingerprint: owner.Fingerprint, ProjectionKey: owner.PhysicalID,
				Action: ProjectionAction{ID: owner.ID, Kind: ActionSkillLink, Target: owner.Target, ProjectionKey: owner.PhysicalID},
			}, ProjectionDeleteTarget, "", "remove old guide"))
		}
		return SurfaceInspection{Revision: "host", Projections: projections}
	}}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}

	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.calls) != 1 || len(adapter.calls[0].ownership) != 1 || adapter.calls[0].ownership[0].ID != "skill:old-guide" {
		t.Fatalf("update residual ownership = %#v", adapter.calls)
	}
	if !hasPhaseActionID(plan.Phases(), ConsentReversibleLocal, "skill:new-guide") || !hasPhaseActionID(plan.Phases(), ConsentDestructiveCleanup, "skill:old-guide") {
		t.Fatalf("update phases = %#v", plan.Phases())
	}
}

func TestIssue518UpdateRequiresForceToRetireDriftedResidualProjection(t *testing.T) {
	oldTarget := filepath.Join(t.TempDir(), "old-guide")
	newTarget := filepath.Join(t.TempDir(), "new-guide")
	intent := receipt.ActivationIntent{
		PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1,
		Selection: pack.ResourceSelection{Mode: pack.SelectionAll},
	}
	state := receipt.ActivationState{
		Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true,
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:" + oldTarget, ProjectionID: "skill:old-guide", Target: oldTarget, Fingerprint: "receipt-digest",
			PackID: "app", Surface: pack.SurfaceAgents,
		}},
	}
	p := pack.Pack{
		ID: "app", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{{Kind: "skill", ID: "new-guide", Source: "new-guide", Bindings: testCapabilityBindings("new-guide")}},
	}
	observation := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{
		{
			ID: "skill:new-guide", ObservedFingerprint: "missing", DesiredFingerprint: "new-digest",
			Action: ProjectionAction{ID: "skill:new-guide", Target: newTarget, Description: "install new guide"},
		},
		RemovalCandidate(ObservedProjection{
			ID: "skill:old-guide", Exists: true, ObservedFingerprint: "broken", ProjectionKey: "path:" + oldTarget,
			Action: ProjectionAction{ID: "skill:old-guide", Kind: ActionSkillLink, Target: oldTarget, ProjectionKey: "path:" + oldTarget},
		}, ProjectionDeleteTarget, "", "remove old guide"),
	}}

	ordinary, _, _ := updateFixture([]pack.Pack{p}, state, observation)
	ordinaryPlan, err := PreviewUpdate(context.Background(), ordinary, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if ordinaryPlan.Applicable() || len(ordinaryPlan.Blockers()) != 1 || hasPhaseActionID(ordinaryPlan.Phases(), ConsentDestructiveCleanup, "skill:old-guide") {
		t.Fatalf("ordinary drift plan: disposition=%s blockers=%#v phases=%#v", ordinaryPlan.Disposition(), ordinaryPlan.Blockers(), ordinaryPlan.Phases())
	}

	forced, _, _ := updateFixture([]pack.Pack{p}, state, observation)
	forcedPlan, err := PreviewUpdate(context.Background(), forced, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if !forcedPlan.Applicable() || len(forcedPlan.Blockers()) != 0 || !hasPhaseActionID(forcedPlan.Phases(), ConsentDestructiveCleanup, "skill:old-guide") {
		t.Fatalf("forced drift plan: disposition=%s blockers=%#v phases=%#v", forcedPlan.Disposition(), forcedPlan.Blockers(), forcedPlan.Phases())
	}
}

func TestIssue518DistinctResourcesTargetingOnePathBlockBeforeMutation(t *testing.T) {
	target := filepath.Join(t.TempDir(), "shared.md")
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{Kind: "skill", ID: "one", Source: "one.md"},
		{Kind: "skill", ID: "two", Source: "two.md"},
	}}
	observation := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{
		{ID: "skill:one", DesiredFingerprint: "same", Action: ProjectionAction{ID: "skill:one", Target: target, Content: "same"}},
		{ID: "skill:two", DesiredFingerprint: "same", Action: ProjectionAction{ID: "skill:two", Target: target, Content: "same"}},
	}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	store := &fakeActivationStore{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}

	plan, err := Preview(context.Background(), deps, ActivationRequest{PackID: "app", Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Applicable() || len(plan.Blockers()) == 0 || len(plan.Phases()) != 0 {
		t.Fatalf("target collision was not blocked: disposition=%s blockers=%+v phases=%+v", plan.Disposition(), plan.Blockers(), plan.Phases())
	}
	if len(adapter.actions) != 0 || len(store.saves) != 0 {
		t.Fatalf("target collision mutated state: actions=%+v saves=%d", adapter.actions, len(store.saves))
	}

	intent := receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}
	deactivationStore := &fakeActivationStore{state: receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true}}
	deactivationAdapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	deactivationDeps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: deactivationStore, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: deactivationAdapter}}
	deactivationPlan, err := PreviewDeactivate(context.Background(), deactivationDeps, DeactivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if deactivationPlan.Applicable() || len(deactivationPlan.Blockers()) == 0 || len(deactivationPlan.Phases()) != 0 || len(deactivationAdapter.actions) != 0 || len(deactivationStore.saves) != 0 {
		t.Fatalf("deactivation target collision was not blocked before mutation: disposition=%s blockers=%+v phases=%+v", deactivationPlan.Disposition(), deactivationPlan.Blockers(), deactivationPlan.Phases())
	}
}

func TestIssue518ForceUpdateIsLimitedToReceiptOwnedTargets(t *testing.T) {
	target := filepath.Join(t.TempDir(), "guide.md")
	p := pack.Pack{ID: "app", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	state := receipt.ActivationState{
		Intent: receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}},
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:" + target, ProjectionID: "skill:guide", Target: target, Fingerprint: "receipt-digest",
			PackID: "app", Surface: pack.SurfaceAgents,
		}},
		SnapshotManaged: true,
	}
	state.Intents = []receipt.ActivationIntent{state.Intent}
	drifted := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{
		ID: "skill:guide", Exists: true, ObservedFingerprint: "user-edit", DesiredFingerprint: "catalog-current", AdapterProvenance: "test-adapter/v1",
		Action: ProjectionAction{ID: "skill:guide", Target: target, Content: "catalog-current", Description: "write guide", AdapterProvenance: "test-adapter/v1"},
	}}}

	ordinary, _, _ := updateFixture([]pack.Pack{p}, state, drifted)
	ordinaryPlan, err := PreviewUpdate(context.Background(), ordinary, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if ordinaryPlan.Applicable() || len(ordinaryPlan.Phases()) != 0 {
		t.Fatalf("ordinary drift was writable: disposition=%s phases=%+v", ordinaryPlan.Disposition(), ordinaryPlan.Phases())
	}

	forced, _, _ := updateFixture([]pack.Pack{p}, state, drifted)
	forcedPlan, err := PreviewUpdate(context.Background(), forced, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if !forcedPlan.Applicable() || len(forcedPlan.Phases()) != 1 || len(forcedPlan.Phases()[0].Actions) != 1 {
		t.Fatalf("receipt-owned force was not actionable: disposition=%s blockers=%+v phases=%+v", forcedPlan.Disposition(), forcedPlan.Blockers(), forcedPlan.Phases())
	}

	foreignObservation := drifted
	foreignObservation.Projections = append([]ObservedProjection(nil), drifted.Projections...)
	foreignObservation.Projections[0].Action.Target = filepath.Join(t.TempDir(), "foreign.md")
	foreign, _, _ := updateFixture([]pack.Pack{p}, state, foreignObservation)
	foreignPlan, err := PreviewUpdate(context.Background(), foreign, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if foreignPlan.Applicable() || len(foreignPlan.Phases()) != 0 {
		t.Fatalf("force escaped receipt ownership: disposition=%s phases=%+v", foreignPlan.Disposition(), foreignPlan.Phases())
	}
}

func TestIssue518ForceDeactivationIsLimitedToReceiptOwnedTargets(t *testing.T) {
	target := filepath.Join(t.TempDir(), "guide")
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	state := receipt.ActivationState{
		Intent: receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}},
		Ownership: []receipt.ProjectionOwnership{{
			ID: "path:" + target, ProjectionID: "skill:guide", Target: target, Fingerprint: "receipt-digest",
			PackID: "app", Surface: pack.SurfaceAgents,
		}},
		SnapshotManaged: true,
	}
	state.Intents = []receipt.ActivationIntent{state.Intent}
	drifted := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{
		ID: "skill:guide", Exists: true, ObservedFingerprint: "user-edit", AdapterProvenance: "test-adapter/v1",
		Action: ProjectionAction{ID: "skill:guide", Target: target, Description: "remove guide", AdapterProvenance: "test-adapter/v1"},
	}}}

	ordinary, _, _ := deactivationFixture([]pack.Pack{p}, state, drifted)
	ordinaryPlan, err := PreviewDeactivate(context.Background(), ordinary, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if ordinaryPlan.Applicable() || len(ordinaryPlan.Phases()) != 0 {
		t.Fatalf("ordinary drift was removable: disposition=%s phases=%+v", ordinaryPlan.Disposition(), ordinaryPlan.Phases())
	}

	forced, _, _ := deactivationFixture([]pack.Pack{p}, state, drifted)
	forcedPlan, err := PreviewDeactivate(context.Background(), forced, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if !forcedPlan.Applicable() || len(forcedPlan.Phases()) != 1 || forcedPlan.Phases()[0].Kind != ConsentDestructiveCleanup {
		t.Fatalf("receipt-owned force deactivation was not actionable: disposition=%s blockers=%+v phases=%+v", forcedPlan.Disposition(), forcedPlan.Blockers(), forcedPlan.Phases())
	}

	foreignObservation := drifted
	foreignObservation.Projections = append([]ObservedProjection(nil), drifted.Projections...)
	foreignObservation.Projections[0].Action.Target = filepath.Join(t.TempDir(), "foreign")
	foreign, _, _ := deactivationFixture([]pack.Pack{p}, state, foreignObservation)
	foreignPlan, err := PreviewDeactivate(context.Background(), foreign, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if foreignPlan.Applicable() || len(foreignPlan.Phases()) != 0 {
		t.Fatalf("force deactivation escaped receipt ownership: disposition=%s phases=%+v", foreignPlan.Disposition(), foreignPlan.Phases())
	}
}
