package lifecycle

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/pack"
)

func TestEvaluateRuntimeModesTriStateStaleFallbackAndDeterminism(t *testing.T) {
	p := runtimeTestPack()
	now := time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC)
	records := []pack.RuntimeModeEvidence{
		runtimeTestEvidence("skill", "fallback", nil, nil),
		runtimeTestEvidence("skill", "primary",
			[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationAvailable, now)},
			[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationUnverified, pack.ObservationReasonObserverError, now)}),
		runtimeTestEvidence("skill", "unavailable",
			[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationUnavailable, now)},
			[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationUnverified, pack.ObservationReasonObserverError, now)}),
	}

	first, err := pack.EvaluateRuntimeModes(p, records, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pack.EvaluateRuntimeModes(p, records, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("evaluation changed across identical rerun")
	}
	if got := []pack.RuntimeModeState{first[0].State, first[1].State, first[2].State}; !reflect.DeepEqual(got, []pack.RuntimeModeState{pack.RuntimeModeAvailable, pack.RuntimeModeUnverified, pack.RuntimeModeUnavailable}) {
		t.Fatalf("states = %v", got)
	}
	if got := first[2].Affected; !reflect.DeepEqual(got, []string{
		"authority:secret_use:vercel_account",
		"requirement:authentication:service",
	}) {
		t.Fatalf("mixed unavailable/unverified affected identities = %v", got)
	}
	if first[1].FallbackState == nil || *first[1].FallbackState != pack.RuntimeModeAvailable {
		t.Fatalf("fallback truth = %#v", first[1].FallbackState)
	}

	staleRecords := append([]pack.RuntimeModeEvidence(nil), records...)
	staleRecords[1] = runtimeTestEvidence("skill", "primary",
		[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationAvailable, now.Add(-2*time.Hour))},
		[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationAvailable, pack.ObservationReasonVerified, now)})
	stale, err := pack.EvaluateRuntimeModes(p, staleRecords, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if stale[1].State != pack.RuntimeModeUnverified || stale[1].Evidence.Requirements[0].Reason != pack.ObservationReasonStale {
		t.Fatalf("stale result = %#v", stale[1])
	}

	futureRecords := append([]pack.RuntimeModeEvidence(nil), records...)
	futureRecords[1] = runtimeTestEvidence("skill", "primary",
		[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationAvailable, now.Add(time.Minute))},
		[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationAvailable, pack.ObservationReasonVerified, now)})
	future, err := pack.EvaluateRuntimeModes(p, futureRecords, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if future[1].State != pack.RuntimeModeUnverified || future[1].Evidence.Requirements[0].Reason != pack.ObservationReasonStale {
		t.Fatalf("future-dated result = %#v", future[1])
	}
}

func TestEvaluateRuntimeModesRequiresExactCoverageAndSecretSafeDiagnostics(t *testing.T) {
	p := runtimeTestPack()
	now := time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC)
	valid := []pack.RuntimeModeEvidence{
		runtimeTestEvidence("skill", "fallback", nil, nil),
		runtimeTestEvidence("skill", "primary",
			[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationAvailable, now)},
			[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationAvailable, pack.ObservationReasonVerified, now)}),
		runtimeTestEvidence("skill", "unavailable",
			[]pack.RuntimeRequirementObservation{runtimeRequirementObservation(pack.ObservationAvailable, now)},
			[]pack.RuntimeAuthorityObservation{runtimeAuthorityObservation(pack.ObservationAvailable, pack.ObservationReasonVerified, now)}),
	}
	cases := map[string][]pack.RuntimeModeEvidence{
		"missing":   valid[:2],
		"duplicate": append(append([]pack.RuntimeModeEvidence(nil), valid...), valid[0]),
		"extra":     append(append([]pack.RuntimeModeEvidence(nil), valid...), runtimeTestEvidence("skill", "extra", nil, nil)),
	}
	mismatch := append([]pack.RuntimeModeEvidence(nil), valid...)
	mismatch[1].Evidence.Requirements[0].ID = "other"
	cases["mismatch"] = mismatch
	for name, records := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := pack.EvaluateRuntimeModes(p, records, now, time.Hour)
			if err == nil {
				t.Fatal("expected rejection")
			}
			if strings.Contains(err.Error(), "top-secret") {
				t.Fatalf("diagnostic exposed secret: %v", err)
			}
		})
	}
}

func runtimeTestPack() pack.Pack {
	requirement := pack.RuntimeRequirement{Kind: pack.RuntimeRequirementAuthentication, ID: "service"}
	authority := pack.RuntimeAuthority{Kind: pack.RuntimeAuthoritySecretUse, Scope: pack.RuntimeScopeVercelAccount}
	return pack.Pack{Resources: []pack.Resource{{ID: "skill", RuntimeModes: []pack.RuntimeMode{
		{ID: "fallback", Role: pack.RuntimeModeFallbackOnly, Requirements: []pack.RuntimeRequirement{}, Authorities: []pack.RuntimeAuthority{}, Effects: []pack.RuntimeEffect{}, Fallback: pack.RuntimeFallback{Kind: pack.RuntimeFallbackNone}, OnUnavailable: pack.RuntimeFailBeforeEffects},
		{ID: "primary", Role: pack.RuntimeModePrimary, Requirements: []pack.RuntimeRequirement{requirement}, Authorities: []pack.RuntimeAuthority{authority}, Effects: []pack.RuntimeEffect{{Kind: pack.RuntimeEffectUpload, Scope: pack.RuntimeScopeDeploymentPayload}}, Fallback: pack.RuntimeFallback{Kind: pack.RuntimeFallbackMode, Mode: "fallback"}, OnUnavailable: pack.RuntimeFailBeforeEffects},
		{ID: "unavailable", Role: pack.RuntimeModePrimary, Requirements: []pack.RuntimeRequirement{requirement}, Authorities: []pack.RuntimeAuthority{authority}, Effects: []pack.RuntimeEffect{}, Fallback: pack.RuntimeFallback{Kind: pack.RuntimeFallbackNone}, OnUnavailable: pack.RuntimeFailBeforeEffects},
	}}}}
}

func runtimeTestEvidence(resourceID, modeID string, requirements []pack.RuntimeRequirementObservation, authorities []pack.RuntimeAuthorityObservation) pack.RuntimeModeEvidence {
	if requirements == nil {
		requirements = []pack.RuntimeRequirementObservation{}
	}
	if authorities == nil {
		authorities = []pack.RuntimeAuthorityObservation{}
	}
	return pack.RuntimeModeEvidence{ResourceID: resourceID, ModeID: modeID, Evidence: pack.RuntimeEvidence{Requirements: requirements, Authorities: authorities}}
}

func runtimeRequirementObservation(state pack.ObservationState, observedAt time.Time) pack.RuntimeRequirementObservation {
	reason := pack.ObservationReasonVerified
	if state == pack.ObservationUnavailable {
		reason = pack.ObservationReasonNotFound
	}
	return pack.RuntimeRequirementObservation{
		Kind: pack.RuntimeRequirementAuthentication, ID: "service",
		RuntimeObservation: pack.RuntimeObservation{State: state, Reason: reason, ObservedAt: observedAt.Format(time.RFC3339), ObserverRevision: "observer-v1", RedactedIdentity: "top-secret"},
	}
}

func runtimeAuthorityObservation(state pack.ObservationState, reason pack.ObservationReason, observedAt time.Time) pack.RuntimeAuthorityObservation {
	return pack.RuntimeAuthorityObservation{
		Kind: pack.RuntimeAuthoritySecretUse, Scope: pack.RuntimeScopeVercelAccount,
		RuntimeObservation: pack.RuntimeObservation{State: state, Reason: reason, ObservedAt: observedAt.Format(time.RFC3339), ObserverRevision: "observer-v1", RedactedIdentity: "top-secret"},
	}
}

func TestUnverifiedRuntimeModeEvidenceBuildsExactPortableSkeleton(t *testing.T) {
	now := time.Date(2026, 7, 25, 12, 0, 0, 0, time.FixedZone("test", -5*60*60))
	p := runtimeTestPack()
	records, err := pack.UnverifiedRuntimeModeEvidence(p, now, "adapter-v1")
	if err != nil {
		t.Fatal(err)
	}
	results, err := pack.EvaluateRuntimeModes(p, records, now.UTC(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %#v", results)
	}
	for _, result := range results {
		if result.ModeID == "primary" && (result.Role != pack.RuntimeModePrimary || result.OnUnavailable != pack.RuntimeFailBeforeEffects) {
			t.Fatalf("complete mode policy not preserved: %#v", result)
		}
		if len(result.Requirements) == 0 && len(result.Authorities) == 0 {
			if result.State != pack.RuntimeModeAvailable {
				t.Fatalf("%s:%s state = %s", result.ResourceID, result.ModeID, result.State)
			}
			continue
		}
		if result.State != pack.RuntimeModeUnverified {
			t.Fatalf("%s:%s state = %s", result.ResourceID, result.ModeID, result.State)
		}
		for _, fact := range result.Evidence.Requirements {
			if fact.ObservedAt != "2026-07-25T17:00:00Z" || fact.ObserverRevision != "adapter-v1" || fact.Reason != pack.ObservationReasonObserverError {
				t.Fatalf("requirement fact = %#v", fact)
			}
		}
	}
}

func TestRuntimeModeFingerprintIgnoresFreshTimestampButSealsSemanticChanges(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	p := runtimeTestPack()
	firstEvidence, _ := pack.UnverifiedRuntimeModeEvidence(p, now, "adapter-v1")
	secondEvidence, _ := pack.UnverifiedRuntimeModeEvidence(p, now.Add(time.Second), "adapter-v1")
	first, err := pack.EvaluateRuntimeModes(p, firstEvidence, now.Add(2*time.Second), pack.RuntimeEvidenceFreshness)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pack.EvaluateRuntimeModes(p, secondEvidence, now.Add(2*time.Second), pack.RuntimeEvidenceFreshness)
	if err != nil {
		t.Fatal(err)
	}
	if digestJSON(runtimeModeFingerprints(first)) != digestJSON(runtimeModeFingerprints(second)) {
		t.Fatal("fresh timestamp alone changed sealed runtime semantics")
	}
	changedEvidence, _ := pack.UnverifiedRuntimeModeEvidence(p, now.Add(time.Second), "adapter-v2")
	changed, err := pack.EvaluateRuntimeModes(p, changedEvidence, now.Add(2*time.Second), pack.RuntimeEvidenceFreshness)
	if err != nil {
		t.Fatal(err)
	}
	if digestJSON(runtimeModeFingerprints(first)) == digestJSON(runtimeModeFingerprints(changed)) {
		t.Fatal("observer revision change did not change sealed runtime semantics")
	}
}
