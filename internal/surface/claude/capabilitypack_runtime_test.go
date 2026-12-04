package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

// testObservedAt is the fixed injected-clock instant of test inspections.
var testObservedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

func TestBindAdapterProvenancePreservesDetailedIdentityAndKeepsDeletePayloadClean(t *testing.T) {
	inspection := lifecycle.SurfaceInspection{Projections: []lifecycle.ObservedProjection{{Goal: lifecycle.ProjectionAbsent, AdapterProvenance: "sealed-composite-identity", Action: lifecycle.ProjectionAction{Kind: ActionSkillTree, Mode: lifecycle.ProjectionDeleteTarget}}}}
	bindAdapterProvenance(&inspection)
	projection := inspection.Projections[0]
	if projection.AdapterProvenance != "sealed-composite-identity" || projection.Action.AdapterProvenance != "" {
		t.Fatalf("provenance = observed:%q action:%q", projection.AdapterProvenance, projection.Action.AdapterProvenance)
	}
}

func TestClaudePersonalSkillTopologyDoesNotClaimSharedAgentsTarget(t *testing.T) {
	target := filepath.Join(t.TempDir(), ".claude", "skills", "ask-matt")
	inspection := lifecycle.SurfaceInspection{Projections: []lifecycle.ObservedProjection{{
		ID: "skill:ask-matt", Action: lifecycle.ProjectionAction{Kind: ActionSkillLink, Target: target},
	}}}
	bindAdapterProvenance(&inspection)
	projection := inspection.Projections[0]
	if projection.Shared || projection.Action.Shared {
		t.Fatalf("Claude personal skill was misclassified as shared: %+v", projection)
	}
}

type ownershipStore struct {
	state receipt.ActivationState
}

func ownershipPackResolver(packs map[string]pack.Pack) pack.IntentPackResolver {
	return func(_ context.Context, id, version string, _ pack.CatalogRef) (pack.Pack, error) {
		p, ok := packs[id+"@"+version]
		if !ok {
			p, ok = packs[id]
		}
		if !ok || p.Version != version {
			return pack.Pack{}, fmt.Errorf("Pack %s@%s is unavailable", id, version)
		}
		return p, nil
	}
}

func (s ownershipStore) LoadSnapshot(context.Context, pack.Surface) (receipt.ActivationState, error) {
	return s.state, nil
}
func (s ownershipStore) SaveSnapshot(context.Context, pack.Surface, int, receipt.ActivationState) (int, error) {
	return 1, nil
}

type staticRuntimeEvidence []RuntimeEvidence

func (s staticRuntimeEvidence) ObserveRuntimeEvidence(context.Context) []RuntimeEvidence {
	return append([]RuntimeEvidence(nil), s...)
}

func TestRuntimeEvidenceIsBoundToEveryCurrentProjectionFact(t *testing.T) {
	pack := pack.Pack{ID: "pack", Version: "3.0.0"}
	auth := AuthorizationObservation{PolicyObserved: true, ToolPermissionObserved: true}
	projections := []lifecycle.ObservedProjection{
		{ID: "skill:one", Goal: lifecycle.ProjectionPresent, ObservedFingerprint: "one", DesiredFingerprint: "one", Action: lifecycle.ProjectionAction{Kind: ActionSkillLink}},
		{ID: "agent:reviewer", Goal: lifecycle.ProjectionPresent, ObservedFingerprint: "agent", DesiredFingerprint: "agent", Action: lifecycle.ProjectionAction{Kind: ActionAgentFile}},
	}
	evidence := []RuntimeEvidence{NewRuntimeEvidence(pack, projections[0], "2.1.203", auth, "loading"), NewRuntimeEvidence(pack, projections[1], "2.1.203", auth, "loading")}
	a := (&SurfaceAdapter{}).WithRuntimeEvidence(staticRuntimeEvidence(evidence))
	usable, observed, facts := a.runtimeReadiness(context.Background(), pack, projections, VersionObservation{Version: "2.1.203"}, auth)
	if !usable || !observed || len(facts) != 2 {
		t.Fatalf("usable=%v observed=%v facts=%v", usable, observed, facts)
	}
	projections[0].DesiredFingerprint = "changed-definition"
	if usable, observed, _ := a.runtimeReadiness(context.Background(), pack, projections, VersionObservation{Version: "2.1.203"}, auth); usable || observed {
		t.Fatal("definition change retained stale evidence")
	}
	projections[0].DesiredFingerprint = "one"
	pack.Version = "3.0.1"
	if usable, observed, _ := a.runtimeReadiness(context.Background(), pack, projections, VersionObservation{Version: "2.1.203"}, auth); usable || observed {
		t.Fatal("pack version change retained stale evidence")
	}
}

func TestCapabilityPackOwnershipProviderUsesAllActiveIntentsAndPersistedAliases(t *testing.T) {
	home := t.TempDir()
	layout := NewCanonicalLayout(home)
	agent := func(id, name string) pack.Resource {
		return pack.Resource{Kind: "agent", ID: id, Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: name}}}
	}
	packs := map[string]pack.Pack{
		"one": {ID: "one", Version: "1", Resources: []pack.Resource{agent("run", "run")}},
		"two": {ID: "two", Version: "2", Resources: []pack.Resource{agent("check", "check")}},
	}
	for _, name := range []string{"one-run", "two-check"} {
		target := filepath.Join(layout.AgentsDir, name)
		if err := os.MkdirAll(layout.AgentsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target+".md", []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := receipt.ActivationState{
		Intent: receipt.ActivationIntent{PackID: "retired", Version: "9", Surface: pack.SurfaceClaude, Active: false},
		Intents: []receipt.ActivationIntent{
			{PackID: "retired", Version: "9", Surface: pack.SurfaceClaude, Active: false},
			{PackID: "one", Version: "1", Surface: pack.SurfaceClaude, Active: true, Aliases: []receipt.SurfaceAlias{{Kind: "agent", ID: "run", Name: "one-run"}}},
			{PackID: "two", Version: "2", Surface: pack.SurfaceClaude, Active: true, Aliases: []receipt.SurfaceAlias{{Kind: "agent", ID: "check", Name: "two-check"}}},
		},
		Ownership: []receipt.ProjectionOwnership{{ID: "agent:one-run", PackID: "one", Surface: pack.SurfaceClaude}, {ID: "agent:two-check", PackID: "two", Surface: pack.SurfaceClaude}},
	}
	snapshot, err := NewCapabilityPackOwnershipProvider(ownershipStore{state}, ownershipPackResolver(packs), layout, t.TempDir()).ObserveOwnership(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Records) != 2 || snapshot.Records[0].ID != "agent:one-run" || snapshot.Records[1].ID != "agent:two-check" {
		t.Fatalf("records=%+v", snapshot.Records)
	}
}

func TestCompleteRuntimeEvidenceDoesNotRequestMoreRuntimeEvidence(t *testing.T) {
	home := t.TempDir()
	layout := NewCanonicalLayout(home)
	pack := pack.Pack{ID: "p", Version: "1", Resources: []pack.Resource{{Kind: "agent", ID: "reviewer", Source: "reviewer.md", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: "reviewer"}}}}}
	if err := os.MkdirAll(layout.AgentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(home, "reviewer.md"), filepath.Join(layout.AgentsDir, "reviewer.md")} {
		if err := os.WriteFile(path, []byte("Review the changes."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	auth := AuthorizationObservation{PolicyObserved: true, ToolPermissionObserved: true}
	base := NewSurfaceAdapterWithAuthorization(home, layout, filepath.Join(home, "state"), "claude", &recordingRunner{result: Result{Stdout: "2.1.203"}}, StaticOwnershipSnapshot(OwnershipSnapshot{}), AuthorizationObserverFunc(func(context.Context) AuthorizationObservation { return auth }))
	first, err := base.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack})
	if err != nil {
		t.Fatal(err)
	}
	evidence := []RuntimeEvidence{NewRuntimeEvidence(pack, first.Projections[0], "2.1.203", auth, "loading")}
	complete, err := base.WithRuntimeEvidence(staticRuntimeEvidence(evidence)).InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack})
	if err != nil {
		t.Fatal(err)
	}
	if !complete.Readiness.UsabilityObserved || !complete.Readiness.Usable {
		t.Fatalf("readiness=%+v", complete.Readiness)
	}
	for _, action := range complete.Readiness.PendingHumanActions {
		if strings.Contains(action, "runtime evidence") {
			t.Fatalf("unexpected runtime request: %v", complete.Readiness.PendingHumanActions)
		}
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
	inspection, err := NewSurfaceAdapter("", NewCanonicalLayout(t.TempDir()), "", "claude", &recordingRunner{result: Result{Stdout: "2.1.203"}}, StaticOwnershipSnapshot(OwnershipSnapshot{})).InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: observedAt, Desired: pack})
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
