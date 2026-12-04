package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/localprojection"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

// testObservedAt is the fixed injected-clock instant of test inspections.
var testObservedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

func TestBindAdapterProvenancePublishesCanonicalObservationWithoutChangingAction(t *testing.T) {
	inspection := lifecycle.SurfaceInspection{Projections: []lifecycle.ObservedProjection{{Goal: lifecycle.ProjectionPresent, Action: lifecycle.ProjectionAction{Kind: lifecycle.ActionCodexAgentFile}}}}
	bindAdapterProvenance(&inspection)
	projection := inspection.Projections[0]
	if projection.AdapterProvenance != "agents-projection/v1/codex-agent-file" || projection.Action.AdapterProvenance != "" {
		t.Fatalf("provenance = observed:%q action:%q", projection.AdapterProvenance, projection.Action.AdapterProvenance)
	}
}

func TestUnobservablePackReadinessIsUnknownRatherThanDenied(t *testing.T) {
	adapter := &SurfaceAdapter{}
	observed, err := adapter.inspectReadiness(context.Background(), pack.Pack{ID: "argote"}, lifecycle.SurfaceInspection{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if observed.AuthorizationObserved || observed.Authorized || observed.UsabilityObserved || observed.Usable {
		t.Fatalf("unobservable readiness = %#v", observed)
	}
	matty, err := adapter.inspectReadiness(context.Background(), pack.Pack{ID: "synthetic", Resources: []pack.Resource{{Kind: "skill", ID: "guide"}}}, lifecycle.SurfaceInspection{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if matty.AuthorizationObserved || matty.Authorized || matty.UsabilityObserved || matty.Usable || len(matty.PendingHumanActions) != 0 {
		t.Fatalf("Matty runtime-unobservable readiness = %#v", matty)
	}
	withMetadata, err := adapter.inspectReadiness(context.Background(), pack.Pack{ID: "synthetic", Resources: []pack.Resource{{Kind: "skill", ID: "coordinate"}, {Kind: "lifecycle", ID: "session"}, {Kind: "notice", ID: "license"}}}, lifecycle.SurfaceInspection{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if withMetadata.AuthorizationObserved || withMetadata.Authorized || withMetadata.UsabilityObserved {
		t.Fatalf("skill Pack metadata changed Agents discovery authorization: %#v", withMetadata)
	}
}

func TestBindAdapterProvenancePublishesCanonicalSkillTopology(t *testing.T) {
	target := filepath.Join(t.TempDir(), ".agents", "skills", "ask-matt")
	inspection := lifecycle.SurfaceInspection{Projections: []lifecycle.ObservedProjection{{
		ID: "skill:ask-matt", Action: lifecycle.ProjectionAction{Kind: lifecycle.ActionSkillTree, Target: target},
	}}}
	bindAdapterProvenance(&inspection)
	projection := inspection.Projections[0]
	if projection.ProjectionKey != "path:"+filepath.Clean(target) || !projection.Shared {
		t.Fatalf("Agents shared topology = %+v", projection)
	}
	if projection.Action.ProjectionKey != projection.ProjectionKey || !projection.Action.Shared {
		t.Fatalf("Agents shared action topology = %+v", projection.Action)
	}
}

func TestCodexApplyRollsBackWhenAProjectionCannotBeStaged(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := NewSurfaceAdapter(root, filepath.Join(root, "skills"), filepath.Join(root, ".codex", "agents"), "")
	first := filepath.Join(root, ".codex", "agents", "first.toml")
	err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{
		{ID: "agent:first", Kind: lifecycle.ActionCodexAgentFile, Target: first, Content: "first"},
		{ID: "agent:blocked", Kind: lifecycle.ActionCodexAgentFile, Target: filepath.Join(blocker, "blocked.toml"), Content: "blocked"},
	})
	if err == nil {
		t.Fatal("partial failure unexpectedly succeeded")
	}
	if _, statErr := os.Stat(first); !os.IsNotExist(statErr) {
		t.Fatalf("first projection leaked after failure: %v", statErr)
	}
	got, _ := os.ReadFile(blocker)
	if string(got) != "keep" {
		t.Fatalf("blocker changed: %q", got)
	}
}

func TestCodexResidualInspectionReportsDriftBeforeOwnedRemoval(t *testing.T) {
	root := t.TempDir()
	roles := filepath.Join(root, ".codex", "agents")
	target := filepath.Join(root, ".codex", "agents", "coach.toml")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("owned"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := NewSurfaceAdapter(root, filepath.Join(root, "skills"), roles, "")
	initial, exists, err := localprojection.FingerprintPath(target)
	if err != nil || !exists {
		t.Fatalf("fingerprint: %q %v %v", initial, exists, err)
	}
	if err := os.WriteFile(target, []byte("drifted"), 0o600); err != nil {
		t.Fatal(err)
	}
	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack.Pack{ID: "empty"}, ResidualOwnership: []receipt.ProjectionOwnership{{ID: "agent:coach", Fingerprint: initial, PackID: "pack", Surface: pack.SurfaceAgents}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Projections) != 1 {
		t.Fatalf("projections = %+v", inspection.Projections)
	}
	projection := inspection.Projections[0]
	if projection.ObservedFingerprint == initial || projection.Action.Mode != lifecycle.ProjectionDeleteTarget {
		t.Fatalf("drift was hidden: %+v", projection)
	}
}

func TestInspectionStampsRuntimeModeEvidenceAtTheTransitionObservationTime(t *testing.T) {
	observedAt := time.Date(2026, time.December, 1, 9, 30, 15, 0, time.FixedZone("test", -5*60*60))
	mode := pack.RuntimeMode{
		ID: "primary", Role: pack.RuntimeModePrimary,
		Requirements: []pack.RuntimeRequirement{{Kind: pack.RuntimeRequirementAuthentication, ID: "service"}},
		Authorities:  []pack.RuntimeAuthority{{Kind: pack.RuntimeAuthoritySecretUse, Scope: pack.RuntimeScopeVercelAccount}},
		Effects:      []pack.RuntimeEffect{}, Fallback: pack.RuntimeFallback{Kind: pack.RuntimeFallbackNone}, OnUnavailable: pack.RuntimeFailBeforeEffects,
	}
	pack := pack.Pack{ID: "p", Version: "1", Resources: []pack.Resource{{ID: "guide", RuntimeModes: []pack.RuntimeMode{mode}}}}
	inspection, err := NewSurfaceAdapter(t.TempDir(), "", "", "").InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: observedAt, Desired: pack})
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.RuntimeModeEvidence) != 1 {
		t.Fatalf("runtime-mode evidence = %+v", inspection.RuntimeModeEvidence)
	}
	evidence := inspection.RuntimeModeEvidence[0].Evidence
	if len(evidence.Requirements) != 1 || len(evidence.Authorities) != 1 {
		t.Fatalf("runtime-mode evidence = %+v", evidence)
	}
	for _, got := range []string{evidence.Requirements[0].ObservedAt, evidence.Authorities[0].ObservedAt} {
		if got != "2026-12-01T14:30:15Z" {
			t.Fatalf("observed_at = %q, want the transition observation time 2026-12-01T14:30:15Z", got)
		}
	}
}
