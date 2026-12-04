package lifecycle

import (
	"context"
	"reflect"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue762ConvergedUpdateRetainsCurrentContract(t *testing.T) {
	deps := issue762UpdateFixture("2.0.0")
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Disposition() != PlanConverged {
		t.Fatalf("disposition = %s", plan.Disposition())
	}
	diff := plan.ContractDiff()
	result, err := Apply(context.Background(), deps, ApplyRequest{Plan: plan})
	if err != nil || !result.Verified {
		t.Fatalf("Apply converged update = %#v, err=%v", result, err)
	}
	if !diff.BaselineAvailable || diff.UnavailableReason != "" || len(diff.Added) != 0 || len(diff.Changed) != 0 || len(diff.Removed) != 0 || !reflect.DeepEqual(diff.Retained, []string{"skill:guide"}) {
		t.Fatalf("converged contract diff = %#v, want only retained skill:guide", diff)
	}
}

func TestIssue762VersionChangingUpdateReportsUnavailableHistoricalContract(t *testing.T) {
	deps := issue762UpdateFixture("1.0.0")
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	diff := plan.ContractDiff()
	if len(diff.Added) != 0 || len(diff.Changed) != 0 || len(diff.Removed) != 0 || len(diff.Retained) != 0 {
		t.Fatalf("unavailable historical contract fabricated classifications: %#v", diff)
	}
	if diff.BaselineAvailable || diff.UnavailableReason != "historical_contract_unavailable" {
		t.Fatalf("historical comparison availability = %#v", diff)
	}
	for category, values := range map[string][]string{"added": diff.Added, "changed": diff.Changed, "removed": diff.Removed, "retained": diff.Retained} {
		if values == nil {
			t.Fatalf("%s is not an empty list: %#v", category, diff)
		}
	}
}

func TestIssue762SameVersionMissingReceiptResourceHasUnavailableBaseline(t *testing.T) {
	deps, store := issue762UpdateFixtureWithStore("2.0.0")
	store.state.Intent.Resources = append(store.state.Intent.Resources, pack.ResourceIdentity{Kind: "skill", ID: "missing"})
	store.state.Intents = []receipt.ActivationIntent{store.state.Intent}
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	diff := plan.ContractDiff()
	if diff.BaselineAvailable || len(diff.Retained) != 0 || diff.UnavailableReason != "historical_contract_unavailable" {
		t.Fatalf("missing receipt resource baseline = %#v", diff)
	}
}

func TestIssue762UpdateAliasChangeHasSupportedContractDiff(t *testing.T) {
	deps := issue762UpdateFixture("2.0.0")
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents, Aliases: []receipt.SurfaceAlias{{Kind: "skill", ID: "guide", Name: "renamed"}}})
	if err != nil {
		t.Fatal(err)
	}
	diff := plan.ContractDiff()
	if !diff.BaselineAvailable || !reflect.DeepEqual(diff.Changed, []string{"skill:guide"}) || len(diff.Added) != 0 || len(diff.Removed) != 0 || len(diff.Retained) != 0 {
		t.Fatalf("alias contract diff = %#v", diff)
	}
}

func TestIssue762ActivationAndDeactivationKeepCompleteContractDiffs(t *testing.T) {
	for _, operation := range []Operation{OperationActivate, OperationDeactivate} {
		t.Run(string(operation), func(t *testing.T) {
			deps, store := issue762UpdateFixtureWithStore("2.0.0")
			var plan ReconciliationPlan
			var err error
			if operation == OperationActivate {
				store.state = receipt.ActivationState{}
				plan, err = Preview(context.Background(), deps, ActivationRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
			} else {
				plan, err = PreviewDeactivate(context.Background(), deps, DeactivationRequest{PackID: "contract-fixture", Surface: pack.SurfaceAgents})
			}
			if err != nil {
				t.Fatal(err)
			}
			diff := plan.ContractDiff()
			expected := ContractDiff{BaselineAvailable: true, Added: []string{}, Changed: []string{}, Removed: []string{}, Retained: []string{}}
			if operation == OperationActivate {
				expected.Added = []string{"skill:guide"}
			} else {
				expected.Removed = []string{"skill:guide"}
			}
			if !reflect.DeepEqual(diff, expected) {
				t.Fatalf("%s contract diff = %#v, want %#v", operation, diff, expected)
			}
		})
	}
}

func TestIssue762CustomSelectionDoesNotIncludeUnselectedOrUnrelatedResources(t *testing.T) {
	p := pack.Pack{ID: "contract-fixture", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")},
		{Kind: "skill", ID: "unused", Source: "unused", Bindings: testCapabilityBindings("unused")},
	}}
	selection := pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}}
	intent := receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Selection: selection, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}}
	unrelated := receipt.ActivationIntent{PackID: "unrelated", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "other"}}}
	deps, _, _ := updateFixture([]pack.Pack{p}, receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent, unrelated}})
	plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: p.ID, Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	diff := plan.ContractDiff()
	expected := ContractDiff{BaselineAvailable: true, Added: []string{}, Changed: []string{}, Removed: []string{}, Retained: []string{"skill:guide"}}
	if !reflect.DeepEqual(diff, expected) {
		t.Fatalf("selected contract diff = %#v, want %#v", diff, expected)
	}
}

func issue762UpdateFixture(installedVersion string) Deps {
	deps, _ := issue762UpdateFixtureWithStore(installedVersion)
	return deps
}

func issue762UpdateFixtureWithStore(installedVersion string) (Deps, *fakeActivationStore) {
	p := pack.Pack{ID: "contract-fixture", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	explicit := true
	intent := receipt.ActivationIntent{PackID: p.ID, Version: installedVersion, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}, Explicit: &explicit}
	state := receipt.ActivationState{SchemaVersion: 3, Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true, Ownership: []receipt.ProjectionOwnership{{ID: "path:/tmp/contract-guide", ProjectionID: "skill:guide", Target: "/tmp/contract-guide", Fingerprint: "exact", PackID: p.ID, Surface: pack.SurfaceAgents}}}
	observation := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{ID: "skill:guide", ProjectionKey: "path:/tmp/contract-guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/contract-guide", ProjectionKey: "path:/tmp/contract-guide"}}}}
	deps, _, store := updateFixture([]pack.Pack{p}, state, observation)
	return deps, store
}
