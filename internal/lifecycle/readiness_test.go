package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

type readinessResolver struct{ available bool }

func (r readinessResolver) Resolve(_ context.Context, tool string) (readiness.ExecutableResolution, error) {
	return readiness.ExecutableResolution{Tool: tool, Available: r.available}, nil
}

type recordingReadinessResolver struct {
	paths map[string]string
	calls []string
}

func (r *recordingReadinessResolver) Resolve(_ context.Context, tool string) (readiness.ExecutableResolution, error) {
	r.calls = append(r.calls, tool)
	path := r.paths[tool]
	return readiness.ExecutableResolution{Tool: tool, Available: path != "", Path: path, ResolvedPath: path, Origin: "path"}, nil
}

type recordingAcquirer struct{ calls int }

func (a *recordingAcquirer) ResolveAcquisition(context.Context) (ExecutableAcquisition, error) {
	a.calls++
	return ExecutableAcquisition{Path: "/opt/homebrew/bin/engram", Command: "brew", Args: []string{"install", "reviewed/engram"}, Source: "reviewed/engram", Version: "1.0.0"}, nil
}

type syntheticRequirementAdapter struct {
	applied      bool
	inspectCalls int
	applyCalls   int
	target       string
}

func (a *syntheticRequirementAdapter) InspectSurface(_ context.Context, transition SurfaceTransition) (SurfaceInspection, error) {
	a.inspectCalls++
	fingerprint := strings.Repeat("a", 64)
	observed := ""
	if a.applied {
		observed = fingerprint
	}
	target := a.target
	if target == "" {
		target = "/tmp/synthetic-guide"
	}
	return SurfaceInspection{
		Revision: "synthetic-adapter-v1",
		Projections: []ObservedProjection{{
			ID: "skill:guide", Goal: ProjectionPresent, Exists: a.applied, ObservedFingerprint: observed, DesiredFingerprint: fingerprint, AdapterProvenance: "synthetic-adapter/v1",
			Action: ProjectionAction{ID: "skill:guide", Kind: ActionSkillLink, Target: target, FileMode: 0o644, Description: "project synthetic guide", AdapterProvenance: "synthetic-adapter/v1", PreviewOnly: transition.ProjectRoot != ""},
		}},
	}, nil
}

func (a *syntheticRequirementAdapter) ApplyProjections(_ context.Context, _ []ProjectionAction) *ProjectionActionError {
	a.applyCalls++
	a.applied = true
	return nil
}

func TestStatusPreservesConditionTruthAndAggregatesDimensions(t *testing.T) {
	p := pack.Pack{
		ID:                   "app",
		Version:              "1.0.0",
		Surfaces:             []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessSurfaceAuthorization, pack.ReadinessRuntimeUsability},
		Resources: []pack.Resource{{
			Kind: "skill", ID: "guide", Source: "guide", Description: "Guide",
			Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{},
		}},
		Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	state := receipt.ActivationState{
		Intent:    receipt.ActivationIntent{PackID: p.ID, Surface: pack.SurfaceAgents, Version: p.Version, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}},
		Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}},
	}
	observation := SurfaceInspection{
		Revision: "agents-observation-v1",
		Projections: []ObservedProjection{{
			ID: "skill:guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact",
			Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/guide"},
		}},
		Readiness: readiness.ReadinessObservation{
			AuthorizationObserved: true, Authorized: false,
			UsabilityObserved: false,
			Evidence:          []string{"Agents trust was denied"},
		},
	}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}

	report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Entries) != 1 {
		t.Fatalf("entries = %#v", report.Entries)
	}
	entry := report.Entries[0]
	if entry.Readiness.Configured != readiness.ReadinessTrue || entry.Readiness.Authorized != readiness.ReadinessFalse || entry.Readiness.Usable != readiness.ReadinessUnknown {
		t.Fatalf("readiness = %#v", entry.Readiness)
	}
	if len(entry.Conditions) != 3 {
		t.Fatalf("conditions = %#v", entry.Conditions)
	}
	want := []struct {
		typeName  readiness.ReadinessConditionType
		dimension readiness.ReadinessDimension
		value     readiness.ReadinessValue
		reason    readiness.ReadinessReason
	}{
		{readiness.ConditionProjectionIntegrity, readiness.ReadinessConfigured, readiness.ReadinessTrue, readiness.ReasonProjectionVerified},
		{readiness.ConditionSurfaceAuthorization, readiness.ReadinessAuthorized, readiness.ReadinessFalse, readiness.ReasonAuthorizationDenied},
		{readiness.ConditionRuntimeUsability, readiness.ReadinessUsable, readiness.ReadinessUnknown, readiness.ReasonRuntimeUnobservable},
	}
	for i, expected := range want {
		condition := entry.Conditions[i]
		if condition.Type != expected.typeName || condition.Dimension != expected.dimension || condition.Value != expected.value || condition.Reason != expected.reason {
			t.Fatalf("condition[%d] = %#v", i, condition)
		}
		if condition.Scope.Pack != p.ID || condition.Scope.Surface != pack.SurfaceAgents || condition.Scope.Kind != readiness.ReadinessScopeGlobal || condition.Message == "" || condition.Freshness.ObservedAt == "" || condition.Freshness.ValidityIdentity == "" {
			t.Fatalf("condition[%d] is incomplete: %#v", i, condition)
		}
	}
}

func TestReadinessAggregationFalseDominatesUnknown(t *testing.T) {
	conditions := []readiness.ReadinessCondition{
		{Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown},
		{Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessFalse},
		{Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessTrue},
	}
	if got := readiness.AggregateReadinessDimension(conditions, readiness.ReadinessUsable); got != readiness.ReadinessFalse {
		t.Fatalf("aggregate = %q, want false", got)
	}
	conditions = conditions[:1]
	if got := readiness.AggregateReadinessDimension(conditions, readiness.ReadinessUsable); got != readiness.ReadinessUnknown {
		t.Fatalf("aggregate = %q, want unknown", got)
	}
	conditions = []readiness.ReadinessCondition{{Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessTrue}}
	if got := readiness.AggregateReadinessDimension(conditions, readiness.ReadinessUsable); got != readiness.ReadinessTrue {
		t.Fatalf("aggregate = %q, want true", got)
	}
}

func TestInstalledReceiptPreservesReviewedReadinessObligations(t *testing.T) {
	obligations := []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}
	intent := receipt.ActivationIntent{
		PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true,
		ReadinessObligations: obligations,
		Selection:            pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
		Resources:            []pack.ResourceIdentity{},
	}
	receipts := receipt.ReceiptDocumentFromActivation(receipt.ActivationDocument{Revision: 1, Activations: []receipt.ActivationState{{Intent: intent, Intents: []receipt.ActivationIntent{intent}}}})
	if len(receipts.Receipts) != 1 || len(receipts.Receipts[0].ReadinessObligations) != 2 || receipts.Receipts[0].ExternalRequirements == nil {
		t.Fatalf("installed receipt obligations = %#v", receipts.Receipts)
	}
	restored, err := receipt.ActivationDocumentFromReceipts(receipts)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Activations) != 1 || len(restored.Activations[0].Intent.ReadinessObligations) != 2 {
		t.Fatalf("restored intent obligations = %#v", restored.Activations)
	}
}

func TestProjectReceiptRejectsInvalidExternalRequirementIdentity(t *testing.T) {
	err := validateProjectReceipts([]receipt.InstalledPackReceipt{
		{
			Pack:                 receipt.InstalledPackIdentity{ID: "app", Version: "1.0.0"},
			Surface:              pack.SurfaceAgents,
			ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization},
			ExternalRequirements: []string{"Example Tool"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid external requirements") {
		t.Fatalf("receipt validation error = %v", err)
	}
}

func TestReadinessEvaluationDoesNotDependOnPackOrResourceIdentity(t *testing.T) {
	for _, scope := range []readiness.ReadinessScopeKind{readiness.ReadinessScopeGlobal, readiness.ReadinessScopeProject} {
		var baseline readiness.ReadinessStatus
		for index, identity := range []struct{ pack, resource string }{{"alpha", "guide"}, {"beta", "coordinate"}} {
			resource := pack.ResourceIdentity{Kind: "skill", ID: identity.resource}
			status, conditions := readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
				Pack:    pack.Pack{ID: identity.pack, Version: "1.0.0", ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}},
				Surface: pack.SurfaceAgents, Scope: scope, Resource: &resource, Revision: "synthetic-v1",
				Projections: []readiness.ProjectionStatus{{ID: resource.String(), Health: readiness.ProjectionVerified}},
			})
			if index == 0 {
				baseline = status
			} else if status != baseline {
				t.Fatalf("scope %s changed readiness by identity: first=%#v second=%#v", scope, baseline, status)
			}
			if len(conditions) != 3 || conditions[0].Scope.Pack != identity.pack || conditions[0].Scope.Resource == nil || *conditions[0].Scope.Resource != resource {
				t.Fatalf("scope %s conditions = %#v", scope, conditions)
			}
		}
	}
}

func TestProjectLifecycleUsesIdentityAgnosticReadiness(t *testing.T) {
	var baseline readiness.ReadinessStatus
	for index, identity := range []struct{ pack, resource string }{{"alpha", "guide"}, {"beta", "coordinate"}} {
		root := t.TempDir()
		p := pack.Pack{
			ID: identity.pack, Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
			ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization},
			Requires:             pack.Requirements{Tools: []string{}},
			Resources: []pack.Resource{{Kind: "skill", ID: identity.resource, Source: identity.resource, Description: "Synthetic skill",
				Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings(identity.resource), SurfaceExclusions: []pack.SurfaceExclusion{}}},
			Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
		}
		projectionID := "skill:" + identity.resource
		adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{{
			Revision: "synthetic-v1", Projections: []ObservedProjection{{ID: projectionID, Goal: ProjectionPresent, DesiredFingerprint: "exact", Action: ProjectionAction{ID: projectionID, Target: filepath.Join(root, ".agents", "skills", identity.resource), PreviewOnly: true}}},
		}}}
		preview, err := PreviewProjectInstall(context.Background(), Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}}, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: root, PackyHome: filepath.Join(root, ".packy-test"), Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}, adapter)
		if err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			baseline = preview.ExpectedReadiness
		} else if preview.ExpectedReadiness != baseline {
			t.Fatalf("project lifecycle readiness changed by identity: first=%#v second=%#v", baseline, preview.ExpectedReadiness)
		}
		if preview.ExpectedReadiness.Configured != readiness.ReadinessTrue || len(preview.Conditions) != 3 {
			t.Fatalf("project lifecycle readiness = %#v conditions=%#v", preview.ExpectedReadiness, preview.Conditions)
		}
	}
}

func TestStatusDerivesExternalRequirementConditionFromExistingRequirement(t *testing.T) {
	p := pack.Pack{
		ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization},
		Requires:             pack.Requirements{Tools: []string{"helper"}},
		Resources:            []pack.Resource{{Kind: "skill", ID: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
		Contract:             pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	state := receipt.ActivationState{
		Intent:    receipt.ActivationIntent{PackID: p.ID, Surface: pack.SurfaceAgents, Version: p.Version, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}},
		Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}},
	}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{{
		Revision: "agents-v1", Projections: []ObservedProjection{{ID: "skill:guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/guide"}}},
	}}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, Tools: readinessResolver{}}

	report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	entry := report.Entries[0]
	if entry.Readiness.Usable != readiness.ReadinessFalse {
		t.Fatalf("usable = %q, conditions = %#v", entry.Readiness.Usable, entry.Conditions)
	}
	count := 0
	for _, condition := range entry.Conditions {
		if condition.Type == readiness.ConditionExternalRequirement {
			count++
			if condition.Value != readiness.ReadinessFalse || condition.Reason != readiness.ReasonRequirementMissing || condition.Evidence[0] != "executable:helper" {
				t.Fatalf("external requirement condition = %#v", condition)
			}
		}
	}
	if count != 1 {
		t.Fatalf("external requirement conditions = %d, want one", count)
	}
}

func TestStatusObservesDifferentlyNamedExternalRequirementsWithoutToolDispatch(t *testing.T) {
	for _, scenario := range []struct {
		tool       string
		path       string
		wantValue  readiness.ReadinessValue
		wantReason readiness.ReadinessReason
		wantUsable bool
	}{
		{tool: "synthetic-present", path: "/tmp/synthetic-present", wantValue: readiness.ReadinessTrue, wantReason: readiness.ReasonRequirementAvailable, wantUsable: true},
		{tool: "synthetic-missing", wantValue: readiness.ReadinessFalse, wantReason: readiness.ReasonRequirementMissing, wantUsable: false},
	} {
		t.Run(scenario.tool, func(t *testing.T) {
			p := pack.Pack{
				ID: "synthetic-pack", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
				Requires:  pack.Requirements{Tools: []string{scenario.tool}},
				Resources: []pack.Resource{{Kind: "skill", ID: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
				Contract:  pack.Contract{OptionalModes: []pack.OptionalMode{}},
			}
			state := receipt.ActivationState{
				Intent:    receipt.ActivationIntent{PackID: p.ID, Surface: pack.SurfaceAgents, Version: p.Version, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}},
				Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}},
			}
			adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{{Revision: "agents-v1", Projections: []ObservedProjection{{ID: "skill:guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/guide"}}}}}}
			resolver := &recordingReadinessResolver{paths: map[string]string{scenario.tool: scenario.path}}
			store := &fakeActivationStore{state: state}
			deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, Tools: resolver}

			report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(resolver.calls) != 1 || resolver.calls[0] != scenario.tool {
				t.Fatalf("resolver calls = %#v", resolver.calls)
			}
			var requirement readiness.ReadinessCondition
			for _, condition := range report.Entries[0].Conditions {
				if condition.Type == readiness.ConditionExternalRequirement {
					requirement = condition
				}
			}
			if requirement.Value != scenario.wantValue || requirement.Reason != scenario.wantReason || !strings.Contains(requirement.Message, scenario.tool) {
				t.Fatalf("requirement condition = %#v", requirement)
			}
			if report.Requirement == nil || report.Requirement.Satisfied != scenario.wantUsable {
				t.Fatalf("strict usable gate = %#v, want %t", report.Requirement, scenario.wantUsable)
			}
			if len(store.saves) != 0 || len(adapter.applied) != 0 {
				t.Fatalf("status observation caused side effects: saves=%d applied=%d", len(store.saves), len(adapter.applied))
			}
		})
	}
}

func TestExecutableAcquisitionRequiresExplicitReviewedCapability(t *testing.T) {
	resolver := &recordingReadinessResolver{paths: map[string]string{}}
	acquirer := &recordingAcquirer{}
	p := pack.Pack{
		ID: "acquisition", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		Requires: pack.Requirements{Tools: []string{"engram"}}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
		Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "guide", Invocation: "guide", Mode: "native", Sharing: "exclusive", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilityExternalExecutableAcquisition, ExternalExecutableAcquisition: &pack.ExternalExecutableAcquisitionCapability{Tool: "engram"}}}}}, SurfaceExclusions: []pack.SurfaceExclusion{}}},
	}
	adapter := &fakeSurfaceAdapter{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, Tools: resolver, Acquirers: map[pack.SurfaceCapabilityType]ExecutableAcquirer{pack.SurfaceCapabilityExternalExecutableAcquisition: acquirer}}

	missing, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if acquirer.calls != 1 || !planHasAction(missing, "external:engram:acquire") {
		t.Fatalf("missing executable preview = calls=%d phases=%#v", acquirer.calls, missing.Phases())
	}

	resolver.paths["engram"] = "/opt/reviewed/engram"
	available, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if acquirer.calls != 1 {
		t.Fatalf("available executable invoked acquisition: calls=%d", acquirer.calls)
	}
	if planHasAction(available, "external:engram:acquire") {
		t.Fatalf("available executable preview retained acquisition: phases=%#v", available.Phases())
	}
}

func TestExternalPlanDoesNotInventSetupForOrdinaryToolRequirement(t *testing.T) {
	resolution := readiness.ExecutableResolution{Tool: "synthetic-helper", Available: true, Path: "/tmp/synthetic-helper", Origin: "path"}
	actions, blockers := engine{}.externalPlan(OperationActivate, pack.Pack{}, pack.SurfaceAgents, receipt.ActivationState{}, []readiness.ExecutableResolution{resolution})
	if len(actions) != 0 || len(blockers) != 0 {
		t.Fatalf("ordinary PATH requirement produced setup policy: actions=%#v blockers=%#v", actions, blockers)
	}

	resolution.Available = false
	resolution.Path = ""
	actions, blockers = engine{}.externalPlan(OperationActivate, pack.Pack{}, pack.SurfaceAgents, receipt.ActivationState{}, []readiness.ExecutableResolution{resolution})
	if len(actions) != 0 || len(blockers) != 1 || !strings.Contains(blockers[0].Detail, "missing from PATH") || blockers[0].Remediation != "install synthetic-helper on PATH, then retry" {
		t.Fatalf("missing ordinary requirement = actions=%#v blockers=%#v", actions, blockers)
	}
}

func TestSyntheticExternalRequirementsDrivePreviewApplyStatusAndMissingGate(t *testing.T) {
	packFor := func(id, tool string) pack.Pack {
		return pack.Pack{
			ID: id, Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
			Requires:  pack.Requirements{Tools: []string{tool}},
			Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Synthetic guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
			Contract:  pack.Contract{OptionalModes: []pack.OptionalMode{}},
		}
	}

	present := packFor("synthetic-present", "present-helper")
	presentAdapter := &syntheticRequirementAdapter{}
	presentStore := &fakeActivationStore{}
	presentResolver := &recordingReadinessResolver{paths: map[string]string{"present-helper": "/tmp/present-helper"}}
	presentDeps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{present}}, Receipts: presentStore, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: presentAdapter}, Tools: presentResolver}
	preview, err := Preview(context.Background(), presentDeps, ActivationRequest{PackID: present.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Disposition() != PlanApplicable || preview.Readiness().Usable != readiness.ReadinessTrue || presentAdapter.applyCalls != 0 || len(presentStore.saves) != 0 {
		t.Fatalf("present preview = disposition=%s readiness=%#v apply_calls=%d saves=%d", preview.Disposition(), preview.Readiness(), presentAdapter.applyCalls, len(presentStore.saves))
	}
	approvals := make([]Consent, 0, len(preview.Phases()))
	for _, phase := range preview.Phases() {
		if phase.ApprovalRequired {
			approvals = append(approvals, preview.Approve(phase.Kind))
		}
	}
	result, err := Apply(context.Background(), presentDeps, ApplyRequest{Plan: preview, Approvals: approvals})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || result.Readiness.Usable != readiness.ReadinessTrue || presentAdapter.applyCalls != 1 || len(presentStore.saves) == 0 {
		t.Fatalf("present apply = result=%#v apply_calls=%d saves=%d", result, presentAdapter.applyCalls, len(presentStore.saves))
	}
	status, err := Status(context.Background(), presentDeps, StatusRequest{PackID: present.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if status.Requirement == nil || !status.Requirement.Satisfied || status.Entries[0].Readiness.Usable != readiness.ReadinessTrue {
		t.Fatalf("present strict status = %#v", status)
	}

	missing := packFor("synthetic-missing", "missing-helper")
	missingAdapter := &syntheticRequirementAdapter{}
	missingStore := &fakeActivationStore{}
	missingDeps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{missing}}, Receipts: missingStore, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: missingAdapter}, Tools: &recordingReadinessResolver{paths: map[string]string{}}}
	blocked, err := Preview(context.Background(), missingDeps, ActivationRequest{PackID: missing.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Disposition() != PlanMixed || blocked.Readiness().Usable != readiness.ReadinessFalse || missingAdapter.applyCalls != 0 || len(missingStore.saves) != 0 {
		t.Fatalf("missing preview = disposition=%s readiness=%#v apply_calls=%d saves=%d", blocked.Disposition(), blocked.Readiness(), missingAdapter.applyCalls, len(missingStore.saves))
	}
}

func TestProjectActivationPreviewUsesGenericRequirementResolver(t *testing.T) {
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	p := pack.Pack{
		ID: "synthetic-project", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization},
		Requires:             pack.Requirements{Tools: []string{"project-helper"}},
		Resources:            []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Synthetic guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
		Contract:             pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	adapter := &syntheticRequirementAdapter{target: filepath.Join(project, ".agents", "skills", "guide")}
	resolver := &recordingReadinessResolver{paths: map[string]string{"project-helper": "/tmp/project-helper"}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Tools: resolver}
	install, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if install.Disposition != ProjectInstallPreviewable {
		t.Fatalf("install disposition = %s blockers=%#v", install.Disposition, install.Blockers)
	}
	manifest, err := marshalProjectManifest(install.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := marshalProjectLock(install.Lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), lock, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "PACKY-NOTICES.md"), []byte(install.noticeContent), 0o644); err != nil {
		t.Fatal(err)
	}
	adapter.applied = true
	preview, err := PreviewProjectActivation(context.Background(), deps, ProjectActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Adapter: adapter})
	if err != nil {
		t.Fatal(err)
	}
	var requirement readiness.ReadinessCondition
	for _, condition := range preview.Conditions {
		if condition.Type == readiness.ConditionExternalRequirement {
			requirement = condition
		}
	}
	if requirement.Value != readiness.ReadinessTrue || requirement.Reason != readiness.ReasonRequirementAvailable {
		t.Fatalf("project activation requirement = %#v", requirement)
	}
}

func TestControlledCheckEvidenceInfersOnlyUnobservedAuthorization(t *testing.T) {
	p := pack.Pack{ID: "app", Version: "1.0.0", ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}}
	check := func(state readiness.ControlledCheckState, result readiness.ReadinessValue) readiness.ControlledCheckStatus {
		return readiness.ControlledCheckStatus{State: state, Result: result, ObservedAt: "2026-11-29T00:00:00Z", ValidityIdentity: "check-v1"}
	}
	inferred := readiness.ReadinessReason("authorization-inferred")
	for _, test := range []struct {
		name        string
		observation readiness.ReadinessObservation
		check       readiness.ControlledCheckStatus
		authorized  readiness.ReadinessValue
		reason      readiness.ReadinessReason
		usable      bool
	}{
		{name: "unobserved with current positive evidence", check: check(readiness.ControlledCheckCurrent, readiness.ReadinessTrue), authorized: readiness.ReadinessTrue, reason: inferred, usable: true},
		{name: "observed denial with current positive evidence", observation: readiness.ReadinessObservation{AuthorizationObserved: true}, check: check(readiness.ControlledCheckCurrent, readiness.ReadinessTrue), authorized: readiness.ReadinessFalse, reason: readiness.ReasonAuthorizationDenied},
		{name: "unobserved with current negative evidence", check: check(readiness.ControlledCheckCurrent, readiness.ReadinessFalse), authorized: readiness.ReadinessUnknown, reason: readiness.ReasonAuthorizationUnknown},
		{name: "unobserved with stale positive evidence", check: check(readiness.ControlledCheckStale, readiness.ReadinessTrue), authorized: readiness.ReadinessUnknown, reason: readiness.ReasonAuthorizationUnknown},
		{name: "unobserved without evidence", check: readiness.ControlledCheckStatus{State: readiness.ControlledCheckUnknown}, authorized: readiness.ReadinessUnknown, reason: readiness.ReasonAuthorizationUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, conditions := readiness.EvaluateReadiness(readiness.ReadinessEvaluation{
				Pack: p, Surface: pack.SurfaceAgents, Scope: readiness.ReadinessScopeGlobal, Revision: "synthetic-v1",
				Projections: []readiness.ProjectionStatus{{ID: "skill:guide", Health: readiness.ProjectionVerified}},
				Observation: test.observation, ControlledCheck: &test.check,
			})
			if status.Authorized != test.authorized || status.SatisfiesUsable() != test.usable {
				t.Fatalf("readiness = %#v, want authorized=%s usable gate=%t", status, test.authorized, test.usable)
			}
			for _, condition := range conditions {
				if condition.Type != readiness.ConditionSurfaceAuthorization {
					continue
				}
				if condition.Value != test.authorized || condition.Reason != test.reason {
					t.Fatalf("authorization condition = %#v", condition)
				}
				if test.reason == inferred && (!reflect.DeepEqual(condition.Evidence, []string{"controlled-check:check-v1"}) || condition.Freshness != (readiness.ReadinessFreshness{ObservedAt: "2026-11-29T00:00:00Z", ValidityIdentity: "check-v1"}) || !strings.Contains(condition.Message, "controlled runtime check")) {
					t.Fatalf("inferred authorization condition = %#v", condition)
				}
				return
			}
			t.Fatalf("no authorization condition in %#v", conditions)
		})
	}
}
