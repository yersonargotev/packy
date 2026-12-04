package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

func receiptStatusFixture(t *testing.T, mutate func(*receipt.ActivationState), inspect func(SurfaceTransition) SurfaceInspection) (Deps, *fakeActivationStore, *fakeSurfaceAdapter) {
	t.Helper()
	identity := pack.ResourceIdentity{Kind: "skill", ID: "retired-guide"}
	intent := receipt.ActivationIntent{PackID: "changing", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{identity}}, Resources: []pack.ResourceIdentity{identity}, ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}, ExternalRequirements: []string{}}
	owner := receipt.ProjectionOwnership{ID: "path:/fixture/retired-guide", ProjectionID: identity.String(), Target: "/fixture/retired-guide", PackID: intent.PackID, Surface: intent.Surface, Fingerprint: strings.Repeat("a", 64)}
	state := receipt.ActivationState{Intent: intent, Ownership: []receipt.ProjectionOwnership{owner}}
	if mutate != nil {
		mutate(&state)
	}
	store := &fakeActivationStore{state: state}
	adapter := &fakeSurfaceAdapter{inspect: inspect}
	if inspect == nil {
		adapter.inspect = func(transition SurfaceTransition) SurfaceInspection {
			if !transition.ObservationOnly || transition.Desired.ID != "" || transition.Prior.ID != "" || transition.ReceiptOwnership == nil {
				t.Fatal("historical status consulted manifest projections")
			}
			observed := SurfaceInspection{Revision: "receipt-v1", Readiness: readiness.ReadinessObservation{AuthorizationObserved: true, Authorized: true, UsabilityObserved: true, Usable: true}}
			for _, owner := range transition.ReceiptOwnership {
				observed.Projections = append(observed.Projections, ObservedProjection{ID: owner.ID, Goal: ProjectionPresent, Exists: true, DesiredFingerprint: owner.Fingerprint, ObservedFingerprint: owner.Fingerprint, Action: ProjectionAction{ID: owner.ID, Target: owner.Target}})
			}
			return observed
		}
	}
	current := pack.Pack{ID: "changing", Version: "2.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "replacement"}}, ReadinessObligations: []pack.ReadinessObligation{}}
	return Deps{Catalog: pack.Catalog{Packs: []pack.Pack{current}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}, store, adapter
}

func TestReceiptStatusRetainsHistoricalFactsWithoutCurrentResourceGraph(t *testing.T) {
	deps, store, adapter := receiptStatusFixture(t, nil, nil)
	report, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	entry := report.Entries[0]
	if entry.Pack.Version != "2.0.0" || entry.Intent.Version != "1.0.0" || !entry.UpdateAvailable || !entry.UpdateActionAvailable || entry.HistoricalEvidence.Available || entry.HistoricalEvidence.Message == "" {
		t.Fatalf("identities and evidence: %+v", entry)
	}
	if entry.Projections.Verified != 1 || entry.ProjectionDetails[0].DesiredFingerprint != strings.Repeat("a", 64) || len(entry.Resources) != 0 || len(entry.ResourceSelections) != 0 || len(entry.Contract.Bindings) != 0 {
		t.Fatalf("invented historical semantics: %+v", entry)
	}
	if entry.Readiness.Configured != readiness.ReadinessTrue || entry.Readiness.Authorized != readiness.ReadinessUnknown || entry.Readiness.Usable != readiness.ReadinessUnknown || entry.ControlledCheckActionAvailable {
		t.Fatalf("historical readiness inferred from host observation: %+v", entry)
	}
	if len(store.saves) != 0 || len(adapter.applied) != 0 {
		t.Fatal("status mutated installed state")
	}
	active, err := ActiveStatus(context.Background(), deps)
	if err != nil || len(active.Entries) != 1 || active.Entries[0].InspectionFailed {
		t.Fatalf("active status = %+v, %v", active, err)
	}
}

func TestReceiptStatusRetainsMissingAndDriftedProjectionEvidence(t *testing.T) {
	for _, health := range []readiness.ProjectionHealth{readiness.ProjectionMissing, readiness.ProjectionDrifted} {
		t.Run(string(health), func(t *testing.T) {
			deps, _, _ := receiptStatusFixture(t, nil, func(transition SurfaceTransition) SurfaceInspection {
				owner := transition.ReceiptOwnership[0]
				return SurfaceInspection{Revision: "changed", Projections: []ObservedProjection{{ID: owner.ID, Exists: health != readiness.ProjectionMissing, DesiredFingerprint: owner.Fingerprint, ObservedFingerprint: "changed", Action: ProjectionAction{ID: owner.ID, Target: owner.Target}}}}
			})
			report, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			entry := report.Entries[0]
			if entry.ProjectionDetails[0].Health != health || entry.Readiness.Configured != readiness.ReadinessFalse || !entry.UpdateAvailable {
				t.Fatalf("projection evidence = %+v", entry)
			}
		})
	}
}

func TestReceiptStatusRejectsCorruptHistoricalReceipt(t *testing.T) {
	cases := map[string]func(*receipt.ActivationState){
		"version": func(s *receipt.ActivationState) { s.Intent.Version = "old" },
		"invalid selection": func(s *receipt.ActivationState) {
			s.Intent.Selection.Roots = []pack.ResourceIdentity{{Kind: "skill", ID: "unrecorded"}}
		},
		"duplicate resources": func(s *receipt.ActivationState) {
			s.Intent.Resources = append(s.Intent.Resources, s.Intent.Resources[0])
		},
		"invalid resource": func(s *receipt.ActivationState) { s.Intent.Resources[0].ID = "../escape" },
		"readiness": func(s *receipt.ActivationState) {
			s.Intent.ReadinessObligations = []pack.ReadinessObligation{"invented"}
		},
		"digest":               func(s *receipt.ActivationState) { s.Ownership[0].Fingerprint = "not-a-digest" },
		"physical ownership":   func(s *receipt.ActivationState) { s.Ownership[0].ID = "path:/different" },
		"duplicate projection": func(s *receipt.ActivationState) { s.Ownership = append(s.Ownership, s.Ownership[0]) },
		"unrelated owner": func(s *receipt.ActivationState) {
			other := s.Ownership[0]
			other.PackID = "other"
			s.Ownership = append(s.Ownership, other)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			deps, _, adapter := receiptStatusFixture(t, mutate, nil)
			if _, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents}); err == nil {
				t.Fatal("accepted corrupt receipt")
			}
			if adapter.inspectCalls != 0 {
				t.Fatal("inspected unsafe receipt before validation")
			}
		})
	}
}

func TestReceiptStatusRejectsAdapterThatOmitsOrReinterpretsReceipt(t *testing.T) {
	for _, kind := range []string{"omitted", "target", "digest"} {
		t.Run(kind, func(t *testing.T) {
			deps, _, _ := receiptStatusFixture(t, nil, func(transition SurfaceTransition) SurfaceInspection {
				if kind == "omitted" {
					return SurfaceInspection{}
				}
				owner := transition.ReceiptOwnership[0]
				projection := ObservedProjection{ID: owner.ID, DesiredFingerprint: owner.Fingerprint, ObservedFingerprint: owner.Fingerprint, Exists: true, Action: ProjectionAction{ID: owner.ID, Target: owner.Target}}
				if kind == "target" {
					projection.Action.Target = "/different"
				} else {
					projection.DesiredFingerprint = strings.Repeat("b", 64)
				}
				return SurfaceInspection{Projections: []ObservedProjection{projection}}
			})
			if _, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents}); err == nil {
				t.Fatal("accepted reinterpreted receipt")
			}
		})
	}
}

func TestReceiptStatusExplainsUnavailableFocusedResource(t *testing.T) {
	deps, _, _ := receiptStatusFixture(t, nil, nil)
	_, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents, Resource: "skill:retired-guide"})
	if err == nil || !strings.Contains(err.Error(), "selected in the installed receipt") || !strings.Contains(err.Error(), "historical resource semantics are unavailable") {
		t.Fatalf("focused resource error = %v", err)
	}
}

func TestReceiptStatusRetainsSurfaceRemovedFromCurrentCatalog(t *testing.T) {
	for _, request := range []StatusRequest{{PackID: "changing", Surface: pack.SurfaceAgents}, {}} {
		name := "overview"
		if request.PackID != "" {
			name = "targeted"
		}
		t.Run(name, func(t *testing.T) {
			deps, store, _ := receiptStatusFixture(t, nil, nil)
			deps.Catalog.Packs[0].Surfaces = []pack.Surface{pack.SurfaceClaude}
			deps.Catalog.Packs[0].Resources = nil
			deps.Adapters[pack.SurfaceClaude] = &fakeSurfaceAdapter{}
			report, err := Status(context.Background(), deps, request)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, entry := range report.Entries {
				if entry.Surface != pack.SurfaceAgents {
					continue
				}
				found = true
				if entry.Pack.Version != "2.0.0" || entry.Intent.Version != "1.0.0" || !entry.UpdateAvailable || entry.UpdateActionAvailable || entry.HistoricalEvidence.Available || entry.Projections.Verified != 1 || len(entry.Resources) != 0 || len(entry.ResourceSelections) != 0 || len(entry.Contract.Bindings) != 0 {
					t.Fatalf("removed surface lost receipt evidence: %+v", entry)
				}
			}
			if !found {
				t.Fatalf("active receipted surface omitted: %+v", report)
			}
			if len(store.saves) != 0 {
				t.Fatal("inspection mutated state")
			}
		})
	}
}

func TestReceiptStatusRejectsUnsupportedSurfaceWithoutActiveReceipt(t *testing.T) {
	for _, surface := range []pack.Surface{pack.SurfaceAgents, pack.Surface("unrecognized")} {
		t.Run(string(surface), func(t *testing.T) {
			deps, store, adapter := receiptStatusFixture(t, nil, nil)
			deps.Catalog.Packs[0].Surfaces = []pack.Surface{pack.SurfaceClaude}
			store.state.Intent.Active = false
			_, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: surface})
			if err == nil || (!strings.Contains(err.Error(), "does not support CLI surface") && !strings.Contains(err.Error(), "unsupported CLI surface")) {
				t.Fatalf("unsupported surface error = %v", err)
			}
			if adapter.inspectCalls != 0 {
				t.Fatal("inspected unsupported surface without active receipt")
			}
		})
	}
}

func TestReceiptStatusRejectsSurfaceInconsistentWithMatchingManifest(t *testing.T) {
	deps, _, adapter := receiptStatusFixture(t, nil, nil)
	deps.Catalog.Packs[0].Surfaces = []pack.Surface{pack.SurfaceClaude}
	deps.Catalog.Packs[0].Version = "1.0.0"
	_, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents})
	if err == nil || !strings.Contains(err.Error(), "absent from matching catalog Pack") {
		t.Fatalf("inconsistent surface error = %v", err)
	}
	if adapter.inspectCalls != 0 {
		t.Fatal("inspected manifest-inconsistent receipt")
	}
}
