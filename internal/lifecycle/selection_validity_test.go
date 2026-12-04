package lifecycle

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestShowExplainsPerSurfaceRootAndAllSelectability(t *testing.T) {
	p := pack.Pack{
		ID:       "app",
		Version:  "1.0.0",
		Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{
			{
				Kind: "skill", ID: "consumer",
				Requires: []string{"skill:shared"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "consumer", Mode: "native"}},
			},
			{
				Kind: "skill", ID: "optional", Notices: []string{},
				SurfaceExclusions: []pack.SurfaceExclusion{{
					Surface: pack.SurfaceAgents, Mode: "optional", Code: "unsupported", Reason: "not projected by this host",
				}},
			},
			{
				Kind: "skill", ID: "shared", Notices: []string{},
				SurfaceExclusions: []pack.SurfaceExclusion{{
					Surface: pack.SurfaceAgents, Mode: "mandatory", Code: "unsupported", Reason: "required host support is missing",
				}},
			},
		},
	}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}, Entries: []pack.CatalogEntry{{ID: "app"}}}, Receipts: &fakeActivationStore{}}

	report, err := Show(context.Background(), deps, "app")
	if err != nil {
		t.Fatal(err)
	}
	validity := report.Surfaces[0].Contract.SelectionValidity
	if validity.All.Available {
		t.Fatalf("all unexpectedly selectable: %#v", validity.All)
	}
	if len(validity.All.OptionalExclusions) != 1 ||
		validity.All.OptionalExclusions[0].Resource.String() != "skill:optional" {
		t.Fatalf("optional exclusions = %#v", validity.All.OptionalExclusions)
	}
	roots := map[string]pack.ResourceSelectability{}
	for _, root := range validity.Roots {
		roots[root.Resource.String()] = root
	}
	if roots["skill:optional"].Available ||
		len(roots["skill:optional"].Reasons) != 1 ||
		roots["skill:optional"].Reasons[0].Code != pack.SelectionReasonRootExcluded {
		t.Fatalf("optional custom root = %#v", roots["skill:optional"])
	}
	consumer := roots["skill:consumer"]
	if consumer.Available || len(consumer.Reasons) != 1 ||
		consumer.Reasons[0].Code != pack.SelectionReasonDependencyUnavailable ||
		!reflect.DeepEqual(consumer.Reasons[0].DependencyChain, []pack.ResourceIdentity{
			{Kind: "skill", ID: "consumer"}, {Kind: "skill", ID: "shared"},
		}) {
		t.Fatalf("consumer validity = %#v", consumer)
	}
}

func TestExternalExecutableAcquisitionIsSelectedOnlyWithItsDeclaringResourceClosure(t *testing.T) {
	p := pack.Pack{
		ID: "portable", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Requires: pack.Requirements{Tools: []string{"engram"}},
		Resources: []pack.Resource{
			{Kind: "skill", ID: "memory", Requires: []string{}, Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilityExternalExecutableAcquisition, ExternalExecutableAcquisition: &pack.ExternalExecutableAcquisitionCapability{Tool: "engram"}}}}}, SurfaceExclusions: []pack.SurfaceExclusion{}},
			{Kind: "skill", ID: "plain", Requires: []string{}, Bindings: []pack.Binding{{Surface: pack.SurfaceAgents}}, SurfaceExclusions: []pack.SurfaceExclusion{}},
		},
	}
	resolver := &recordingReadinessResolver{paths: map[string]string{}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{}}, Tools: resolver, Acquirers: map[pack.SurfaceCapabilityType]ExecutableAcquirer{pack.SurfaceCapabilityExternalExecutableAcquisition: &recordingAcquirer{}}}

	plain, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "plain"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if planHasAction(plain, "external:engram:acquire") {
		t.Fatal("unselected acquisition entered the plan")
	}
	selected, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "memory"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !planHasAction(selected, "external:engram:acquire") {
		t.Fatal("selected capability omitted acquisition")
	}
	if planHasAction(selected, "external:engram:setup:agents") {
		t.Fatal("acquisition planned host setup")
	}
}

func planHasAction(plan ReconciliationPlan, id string) bool {
	for _, phase := range plan.Phases() {
		for _, action := range phase.Actions {
			if action.ID == id {
				return true
			}
		}
	}
	return false
}

func TestConflictingSelectionBlocksWithRolesChainsAndNoMutation(t *testing.T) {
	p := pack.Pack{
		ID:       "app",
		Version:  "1.0.0",
		Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{
			{
				Kind: "skill", ID: "consumer",
				Requires: []string{"skill:derived"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "consumer", Mode: "native"}},
			},
			{
				Kind: "skill", ID: "derived", Conflicts: []string{"skill:other"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "derived", Mode: "native"}},
			},
			{
				Kind: "skill", ID: "other", Conflicts: []string{"skill:derived"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "other", Mode: "native"}},
			},
		},
	}
	store := &fakeActivationStore{}
	adapter := &fakeSurfaceAdapter{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
	plan, err := Preview(context.Background(), deps, ActivationRequest{
		PackID: "app", Surface: pack.SurfaceAgents,
		Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{
			{Kind: "skill", ID: "consumer"}, {Kind: "skill", ID: "other"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Disposition() != PlanBlocked {
		t.Fatalf("disposition = %s, blockers=%#v", plan.Disposition(), plan.Blockers())
	}
	var conflict pack.PlanBlocker
	for _, blocker := range plan.Blockers() {
		if blocker.Kind == pack.BlockerResourceConflict {
			conflict = blocker
			break
		}
	}
	for _, want := range []string{
		"skill:derived", "dependency", "skill:consumer -> skill:derived",
		"skill:other", "root",
	} {
		if !strings.Contains(conflict.Detail, want) {
			t.Fatalf("conflict blocker omitted %q: %#v", want, conflict)
		}
	}
	if conflict.Remediation != "remove one explicit root: skill:consumer or skill:other" || strings.Contains(conflict.Detail, "remediation") {
		t.Fatalf("conflict blocker remediation is not typed: %#v", conflict)
	}
	if _, err := Apply(context.Background(), deps, ApplyRequest{Plan: plan}); err == nil {
		t.Fatal("blocked conflict plan applied")
	}
	if len(adapter.applied) != 0 || len(store.saves) != 0 {
		t.Fatalf("blocked conflict mutated state: applied=%#v saves=%d", adapter.applied, len(store.saves))
	}
}

func TestAddingConflictingRootPreservesActiveCustomIntent(t *testing.T) {
	current := pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "left"}}}
	p := pack.Pack{
		ID:       "app",
		Version:  "1.0.0",
		Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{
			{
				Kind: "skill", ID: "left", Conflicts: []string{"skill:right"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "left", Mode: "native"}},
			},
			{
				Kind: "skill", ID: "right", Conflicts: []string{"skill:left"}, Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "right", Mode: "native"}},
			},
		},
	}
	before := receipt.ActivationState{
		SchemaVersion: 1,
		Intent: receipt.ActivationIntent{
			PackID: "app", Surface: pack.SurfaceAgents, Version: "1.0.0", Active: true, Revision: 7, Selection: current,
		},
	}
	store := &fakeActivationStore{state: before}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{}}}

	plan, err := Preview(context.Background(), deps, ActivationRequest{
		PackID: "app", Surface: pack.SurfaceAgents,
		Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "right"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Disposition() != PlanBlocked {
		t.Fatalf("disposition = %s", plan.Disposition())
	}
	if !reflect.DeepEqual(store.state, before) || len(store.saves) != 0 {
		t.Fatalf("preview changed prior intent: before=%#v after=%#v saves=%d", before, store.state, len(store.saves))
	}
}

func TestAllOmitsOptionalSurfaceExclusionsWhileCustomRootBlocks(t *testing.T) {
	p := pack.Pack{
		ID:       "app",
		Version:  "1.0.0",
		Surfaces: []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{
			{
				Kind: "skill", ID: "included", Notices: []string{},
				Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "included", Mode: "native"}},
			},
			{
				Kind: "skill", ID: "optional", Notices: []string{},
				SurfaceExclusions: []pack.SurfaceExclusion{{
					Surface: pack.SurfaceAgents, Mode: "optional", Code: "unsupported", Reason: "not projected by this host",
				}},
			},
		},
	}
	allAdapter := &fakeSurfaceAdapter{}
	allDeps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: allAdapter}}
	allPlan, err := Preview(context.Background(), allDeps, ActivationRequest{
		PackID: "app", Surface: pack.SurfaceAgents,
		Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if allPlan.Disposition() == PlanBlocked || len(allAdapter.calls) != 1 ||
		len(allAdapter.calls[0].desired.Resources) != 1 ||
		allAdapter.calls[0].desired.Resources[0].ID != "included" {
		t.Fatalf("all selection desired facts = plan:%#v calls:%#v", allPlan.Blockers(), allAdapter.calls)
	}
	if exclusions := allPlan.LifecycleContract().SelectionValidity.All.OptionalExclusions; len(exclusions) != 1 ||
		exclusions[0].Resource.String() != "skill:optional" {
		t.Fatalf("all optional exclusions = %#v", exclusions)
	}
	if _, err := newEngine(allDeps).preflightPlan(context.Background(), allPlan); err != nil {
		t.Fatalf("all selection with optional exclusions became stale before Apply: %v", err)
	}

	customStore := &fakeActivationStore{}
	customDeps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: customStore, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{}}}
	customPlan, err := Preview(context.Background(), customDeps, ActivationRequest{
		PackID: "app", Surface: pack.SurfaceAgents,
		Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "optional"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if customPlan.Disposition() != PlanBlocked {
		t.Fatalf("excluded custom root disposition = %s blockers=%#v", customPlan.Disposition(), customPlan.Blockers())
	}
	found := false
	for _, blocker := range customPlan.Blockers() {
		if blocker.Kind == pack.BlockerSelectionUnavailable && strings.Contains(blocker.Detail, "requested root skill:optional") {
			found = true
		}
	}
	if !found || len(customStore.saves) != 0 {
		t.Fatalf("excluded custom root blockers=%#v saves=%d", customPlan.Blockers(), len(customStore.saves))
	}
}
