package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue817ApprovedActivationPreservesUnaliasedContract(t *testing.T) {
	for _, mode := range []pack.SelectionMode{pack.SelectionAll, pack.SelectionCustom} {
		for _, aliased := range []bool{false, true} {
			name := string(mode)
			if aliased {
				name += "/alias"
			} else {
				name += "/original"
			}
			t.Run(name, func(t *testing.T) {
				deps, adapter, store, p := issue817ActivationFixture(t)
				selection := pack.ResourceSelection{Mode: mode}
				if mode == pack.SelectionCustom {
					selection.Roots = []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}
				}
				var aliases []receipt.SurfaceAlias
				expected := "guide"
				if aliased {
					aliases = []receipt.SurfaceAlias{{Kind: "skill", ID: "guide", Name: "renamed"}}
					expected = "renamed"
				}
				plan, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: selection, Aliases: aliases})
				if err != nil {
					t.Fatal(err)
				}
				result, err := Apply(context.Background(), deps, ApplyRequest{Plan: plan, Approvals: []Consent{plan.Approve(ConsentReversibleLocal)}})
				if err != nil || !result.Verified {
					t.Fatalf("approved activation: verified=%v err=%v", result.Verified, err)
				}
				if !reflect.DeepEqual(plan.Pack(), p) {
					t.Fatalf("sealed contract changed: %#v", plan.Pack())
				}
				current, err := deps.Catalog.Show(context.Background(), p.ID)
				if err != nil || !reflect.DeepEqual(current, p) {
					t.Fatalf("catalog contract changed: %#v err=%v", current, err)
				}
				if len(adapter.actions) != 1 || filepath.Base(adapter.actions[0].Target) != expected {
					t.Fatalf("projection actions = %#v", adapter.actions)
				}
				if len(store.saves) != 1 {
					t.Fatalf("activation saves = %d", len(store.saves))
				}
			})
		}
	}
}

func TestIssue817AliasedActivationRejectsRealFreshnessChanges(t *testing.T) {
	for _, change := range []string{"catalog", "state"} {
		t.Run(change, func(t *testing.T) {
			deps, adapter, store, p := issue817ActivationFixture(t)
			plan, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Aliases: []receipt.SurfaceAlias{{Kind: "skill", ID: "guide", Name: "renamed"}}})
			if err != nil {
				t.Fatal(err)
			}
			approval := plan.Approve(ConsentReversibleLocal)
			if change == "catalog" {
				deps.Catalog.Packs[0].Resources[0].Bindings[0].Name = "changed"
			} else {
				store.state.DocumentRevision++
			}
			_, err = Apply(context.Background(), deps, ApplyRequest{Plan: plan, Approvals: []Consent{approval}})
			if !errors.Is(err, receipt.ErrStalePlan) || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("freshness error = %v", err)
			}
			if len(adapter.actions) != 0 || len(store.saves) != 0 {
				t.Fatalf("stale plan mutated projections or state: actions=%v saves=%v", adapter.actions, store.saves)
			}
		})
	}
}

func TestIssue817LifecycleContractAliasesDoNotMutatePack(t *testing.T) {
	_, _, _, p := issue817ActivationFixture(t)
	original := pack.ClonePack(p)
	contract := LifecycleContractFor(p, pack.SurfaceAgents, []receipt.SurfaceAlias{{Kind: "skill", ID: "guide", Name: "renamed"}})
	if len(contract.Bindings) != 1 || contract.Bindings[0].Name != "renamed" {
		t.Fatalf("aliased contract = %#v", contract.Bindings)
	}
	if !reflect.DeepEqual(p, original) {
		t.Fatalf("lifecycle presentation mutated catalog contract: %#v", p)
	}
}

func issue817ActivationFixture(t *testing.T) (Deps, *fakeSurfaceAdapter, *fakeActivationStore, pack.Pack) {
	t.Helper()
	root := t.TempDir()
	p := pack.Pack{ID: "contract-fixture", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	deps, adapter, store := updateFixture([]pack.Pack{pack.ClonePack(p)}, receipt.ActivationState{})
	adapter.inspect = func(transition SurfaceTransition) SurfaceInspection {
		target := filepath.Join(root, transition.Desired.Resources[0].Bindings[0].Name)
		observed := "missing"
		if len(adapter.actions) != 0 {
			observed = "exact"
		}
		return SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{ID: "skill:guide", ProjectionKey: "path:" + target, Exists: observed == "exact", ObservedFingerprint: observed, DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: target, ProjectionKey: "path:" + target}}}}
	}
	return deps, adapter, store, p
}
