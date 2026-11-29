package capabilitypack

import (
	"context"
	"slices"
	"testing"
)

func TestIssue974InactiveSurfaceIgnoresOtherSurfaceOwnershipAndMissingProjections(t *testing.T) {
	pack := Pack{ID: "app", Version: "1.0.0", Surfaces: []Surface{SurfaceAgents, SurfaceClaude}, Resources: []Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	selection := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	agents := ActivationIntent{PackID: "app", Version: "1.0.0", Surface: SurfaceAgents, Active: false, Revision: 2, Selection: selection}
	claude := ActivationIntent{PackID: "app", Version: "1.0.0", Surface: SurfaceClaude, Active: true, Revision: 1, Selection: selection}
	claudeOwnership := ProjectionOwnership{ID: "path:/claude/guide", ProjectionID: "skill:guide", Target: "/claude/guide", Fingerprint: "exact", PackID: "app", Surface: SurfaceClaude}
	agentsOwnership := ProjectionOwnership{ID: "path:/agents/guide", ProjectionID: "skill:guide", Target: "/agents/guide", Fingerprint: "exact", PackID: "app", Surface: SurfaceAgents}
	missing := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{{
		ID: "skill:guide", AdapterProvenance: "test-adapter/v1",
		Action: ProjectionAction{ID: "skill:guide", Target: "/agents/guide", Description: "remove guide", AdapterProvenance: "test-adapter/v1"},
	}}}
	desired := SurfaceInspection{Revision: "host", Projections: []ObservedProjection{missing.Projections[0]}}
	desired.Projections[0].DesiredFingerprint = "exact"

	for _, tc := range []struct {
		name      string
		ownership []ProjectionOwnership
		lifecycle PackLifecycleState
		blockers  []string
		converged bool
	}{
		{name: "other surface active", ownership: []ProjectionOwnership{claudeOwnership}, lifecycle: PackLifecycleInactiveClean, blockers: []string{}, converged: true},
		{name: "single surface", ownership: nil, lifecycle: PackLifecycleInactiveClean, blockers: []string{}, converged: true},
		{name: "same surface residual", ownership: []ProjectionOwnership{agentsOwnership, claudeOwnership}, lifecycle: PackLifecycleInactiveWithResiduals, blockers: []string{"skill:guide is missing"}, converged: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := ActivationState{Intent: agents, Intents: []ActivationIntent{agents, claude}, Ownership: tc.ownership, snapshotManaged: true}
			facade, _, _ := deactivationFixture([]Pack{pack}, state, desired, missing)

			report, err := facade.Status(context.Background(), StatusRequest{PackID: "app", Surface: SurfaceAgents})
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

			plan, err := facade.PreviewDeactivate(context.Background(), DeactivationRequest{PackID: "app", Surface: SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.Disposition() == PlanConverged; got != tc.converged {
				t.Fatalf("repeated deactivation disposition = %s blockers=%+v, want converged=%t", plan.Disposition(), plan.Blockers(), tc.converged)
			}
		})
	}
}
