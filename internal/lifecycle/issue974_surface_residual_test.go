package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue974InactiveSurfaceIgnoresOtherSurfaceOwnershipAndMissingProjections(t *testing.T) {
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	selection := pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}
	agents := receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: false, Revision: 2, Selection: selection}
	claude := receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceClaude, Active: true, Revision: 1, Selection: selection}
	claudeOwnership := receipt.ProjectionOwnership{ID: "path:/claude/guide", ProjectionID: "skill:guide", Target: "/claude/guide", Fingerprint: "exact", PackID: "app", Surface: pack.SurfaceClaude}
	missing := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{
		ID: "skill:guide", AdapterProvenance: "test-adapter/v1",
		Action: ProjectionAction{ID: "skill:guide", Target: "/agents/guide", Description: "remove guide", AdapterProvenance: "test-adapter/v1"},
	}}}
	desired := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{missing.Projections[0]}}
	desired.Projections[0].DesiredFingerprint = "exact"

	for _, tc := range []struct {
		name      string
		ownership []receipt.ProjectionOwnership
		lifecycle PackLifecycleState
		blockers  []string
		converged bool
	}{
		{name: "other surface active", ownership: []receipt.ProjectionOwnership{claudeOwnership}, lifecycle: PackLifecycleInactiveClean, blockers: []string{}, converged: true},
		{name: "single surface", ownership: nil, lifecycle: PackLifecycleInactiveClean, blockers: []string{}, converged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := receipt.ActivationState{Intent: agents, Intents: []receipt.ActivationIntent{agents, claude}, Ownership: tc.ownership, SnapshotManaged: true}
			deps, _, _ := deactivationFixture([]pack.Pack{p}, state, desired, missing)

			report, err := Status(context.Background(), deps, StatusRequest{PackID: "app", Surface: pack.SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			entry := report.Entries[0]
			if entry.LifecycleState != tc.lifecycle {
				t.Fatalf("lifecycle = %s, want %s", entry.LifecycleState, tc.lifecycle)
			}
			if !slices.Equal(entry.Blockers, tc.blockers) {
				t.Fatalf("blockers = %q, want %q", entry.Blockers, tc.blockers)
			}

			plan, err := PreviewDeactivate(context.Background(), deps, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.Disposition() == PlanConverged; got != tc.converged {
				t.Fatalf("repeated deactivation disposition = %s blockers=%+v, want converged=%t", plan.Disposition(), plan.Blockers(), tc.converged)
			}
		})
	}
}
