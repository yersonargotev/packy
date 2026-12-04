package lifecycle

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestResourceGraphForExplainsRootDependencyAssetNoticeAndUnselected(t *testing.T) {
	p := pack.Pack{Resources: []pack.Resource{
		{Kind: "skill", ID: "other"},
		{Kind: "skill", ID: "root", Requires: []string{"command:helper"}, Notices: []string{"notice:terms"}},
		{Kind: "command", ID: "helper", Requires: []string{"asset:script"}},
		{Kind: "asset", ID: "script"},
		{Kind: "notice", ID: "terms"},
	}}
	graph := ResourceGraphFor(p, pack.ResourceSelection{
		Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "root"}},
	}, true)
	got := map[string]pack.ResourceClosureFact{}
	for _, fact := range graph.Resources {
		got[fact.Resource.String()] = fact
	}
	for id, role := range map[string]pack.ResourceRole{
		"skill:root": pack.ResourceRoleRoot, "command:helper": pack.ResourceRoleDependency,
		"asset:script": pack.ResourceRoleAsset, "notice:terms": pack.ResourceRoleNotice,
		"skill:other": pack.ResourceRoleUnselected,
	} {
		if got[id].Role != role {
			t.Fatalf("%s role = %q, want %q", id, got[id].Role, role)
		}
	}
	if chain := got["asset:script"].DependencyChain; len(chain) != 3 ||
		chain[0].String() != "skill:root" || chain[1].String() != "command:helper" || chain[2].String() != "asset:script" {
		t.Fatalf("asset chain = %#v", chain)
	}
}

func TestResourceGraphForAllTreatsEveryOperationalResourceAsSelectableRoot(t *testing.T) {
	p := pack.Pack{Resources: []pack.Resource{
		{Kind: "command", ID: "consumer", Requires: []string{"skill:shared"}},
		{Kind: "skill", ID: "shared"},
	}}
	graph := ResourceGraphFor(p, pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, true)
	for _, fact := range graph.Resources {
		if fact.Resource.Kind != "asset" && fact.Resource.Kind != "notice" &&
			(fact.Role != pack.ResourceRoleRoot || len(fact.DependencyChain) != 1) {
			t.Fatalf("operational resource is not selectable root: %#v", fact)
		}
	}
}

func TestSensitiveEffectOriginsIncludeOnlySurfaceCapabilityDependencies(t *testing.T) {
	p := pack.Pack{ID: "synthetic", Resources: []pack.Resource{
		{Kind: "agent", ID: "reviewer", Permissions: []string{"network"}, Requires: []string{}},
		{Kind: "skill", ID: "workflow", Requires: []string{}, Bindings: []pack.Binding{{
			Surface: pack.SurfaceClaude,
			Capabilities: []pack.SurfaceCapability{{
				Type: pack.SurfaceCapabilityClaudeCompositeSkill,
				ClaudeCompositeSkill: &pack.ClaudeCompositeSkillCapability{
					Dependencies: []pack.ResourceIdentity{{Kind: "agent", ID: "reviewer"}},
					References:   []pack.ResourceIdentity{},
				},
			}},
		}}},
	}}
	selection := pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "workflow"}}}
	activation := []PlannedActivation{{Pack: p, Role: ActivationRequested, Selection: selection}}

	claude := sensitiveEffectOriginsForComposition([]pack.Pack{p}, activation, nil, p.ID, selection, pack.SurfaceClaude)
	if len(claude) != 1 || claude[0].Resource != (pack.ResourceIdentity{Kind: "agent", ID: "reviewer"}) ||
		!reflect.DeepEqual(claude[0].DependencyChain, []pack.ResourceIdentity{{Kind: "skill", ID: "workflow"}, {Kind: "agent", ID: "reviewer"}}) ||
		!reflect.DeepEqual(claude[0].PromptAuthorities, []string{"network"}) {
		t.Fatalf("Claude sensitive effects = %#v", claude)
	}
	if agents := sensitiveEffectOriginsForComposition([]pack.Pack{p}, activation, nil, p.ID, selection, pack.SurfaceAgents); len(agents) != 0 {
		t.Fatalf("Agents sensitive effects = %#v", agents)
	}
}

func TestLifecycleContractForIsCanonicalAndSurfaceScoped(t *testing.T) {
	p := pack.Pack{ID: "lifecycle-fixture", Version: "1.0.0",
		Resources: []pack.Resource{
			{Kind: "agent", ID: "reviewer", Permissions: []string{"network", "filesystem", "network"}, Bindings: []pack.Binding{
				{Surface: pack.SurfaceClaude, Projection: "agent", Name: "fixture-reviewer", Invocation: "@fixture-reviewer", Mode: "native", Sharing: "exclusive"},
				{Surface: pack.SurfaceAgents, Projection: "agent", Name: "reviewer", Invocation: "delegate", Mode: "degraded", Degradation: "no nested delegation", Sharing: "exclusive"},
			}},
			{Kind: "skill", ID: "run", Permissions: []string{"process"}, Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "run", Invocation: "$run", Mode: "native", Sharing: "shared"}}},
		}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{{ID: "deploy", Authorities: []string{"write", "network"}, Fallback: "prompt"}}}}
	aliases := []receipt.SurfaceAlias{{Kind: "skill", ID: "run", Name: "z"}, {Kind: "agent", ID: "reviewer", Name: "a"}}
	got := LifecycleContractFor(p, pack.SurfaceAgents, aliases)
	if got.Counts != (pack.ResourceCounts{Agents: 1, Skills: 1}) {
		t.Fatalf("counts = %#v", got.Counts)
	}
	if !reflect.DeepEqual(got.DependencyClosure, []string{}) {
		t.Fatalf("closure = %#v", got.DependencyClosure)
	}
	if len(got.Bindings) != 2 || got.Bindings[0].ID != "reviewer" || got.Bindings[0].Degradation != "no nested delegation" {
		t.Fatalf("bindings = %#v", got.Bindings)
	}
	if !reflect.DeepEqual(got.PromptAuthorities, []string{"filesystem", "network", "process", "write"}) {
		t.Fatalf("authorities = %#v", got.PromptAuthorities)
	}
	if got.Aliases[0].Kind != "agent" {
		t.Fatalf("contract not canonical: %#v", got)
	}
}

func TestLifecycleOutputsEncodeCollectionsAsArrays(t *testing.T) {
	contract := LifecycleContractFor(pack.Pack{}, pack.SurfaceAgents, nil)
	encoded, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"dependency_closure", "bindings", "exclusions", "optional_modes", "prompt_authorities", "aliases"} {
		if _, ok := decoded[key].([]any); !ok {
			t.Fatalf("%s is not a JSON array: %s", key, encoded)
		}
	}
}

func TestLifecycleCompatibilityIsIndependentFromReadinessAndIntent(t *testing.T) {
	resource := func(binding *pack.Binding, exclusion *pack.SurfaceExclusion) pack.Resource {
		r := pack.Resource{Kind: "instruction", ID: "guide"}
		if binding != nil {
			r.Bindings = []pack.Binding{*binding}
		}
		if exclusion != nil {
			r.SurfaceExclusions = []pack.SurfaceExclusion{*exclusion}
		}
		return r
	}
	tests := []struct {
		name string
		pack pack.Pack
		want Compatibility
	}{
		{"complete", pack.Pack{Resources: []pack.Resource{resource(&pack.Binding{Surface: pack.SurfaceClaude, Mode: "native"}, nil)}}, CompatibilityComplete},
		{"degraded binding", pack.Pack{Resources: []pack.Resource{resource(&pack.Binding{Surface: pack.SurfaceClaude, Mode: "degraded", Degradation: "fallback"}, nil)}}, CompatibilityDegraded},
		{"optional exclusion", pack.Pack{Resources: []pack.Resource{resource(nil, &pack.SurfaceExclusion{Surface: pack.SurfaceClaude, Mode: "optional"})}}, CompatibilityDegraded},
		{"mandatory exclusion", pack.Pack{Resources: []pack.Resource{resource(nil, &pack.SurfaceExclusion{Surface: pack.SurfaceClaude, Mode: "mandatory"})}}, CompatibilityBlocked},
		{"missing outcome", pack.Pack{Resources: []pack.Resource{{Kind: "instruction", ID: "guide"}}}, CompatibilityBlocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contract := LifecycleContractFor(tt.pack, pack.SurfaceClaude, nil)
			if contract.Compatibility != tt.want {
				t.Fatalf("compatibility = %q, want %q", contract.Compatibility, tt.want)
			}
		})
	}
}

func TestLifecycleCompatibilityBlocksExcludedDependencyAndRendersSurfaceExclusion(t *testing.T) {
	p := pack.Pack{Resources: []pack.Resource{
		{Kind: "instruction", ID: "guide", Requires: []string{"lifecycle:memory"}, Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Mode: "native"}}},
		{Kind: "lifecycle", ID: "memory", SurfaceExclusions: []pack.SurfaceExclusion{{Surface: pack.SurfaceClaude, Mode: "optional", Code: "generic-lifecycle-unsupported", Reason: "requires an explicit typed hook"}}},
	}}
	contract := LifecycleContractFor(p, pack.SurfaceClaude, nil)
	if contract.Compatibility != CompatibilityBlocked {
		t.Fatalf("compatibility = %s", contract.Compatibility)
	}
	if len(contract.Exclusions) != 1 || contract.Exclusions[0].ID != "lifecycle:memory" || contract.Exclusions[0].Code != "generic-lifecycle-unsupported" || contract.Exclusions[0].Mode != "optional" {
		t.Fatalf("exclusions = %#v", contract.Exclusions)
	}

	p.Resources[0].Requires = []string{}
	if got := LifecycleContractFor(p, pack.SurfaceClaude, nil).Compatibility; got != CompatibilityDegraded {
		t.Fatalf("independent optional exclusion = %s", got)
	}
}

func TestReconciliationPlanKeepsLifecycleFactsInPlanOrder(t *testing.T) {
	plan := ReconciliationPlan{id: "p", digest: "d", pack: pack.Pack{ID: "lifecycle-report", Version: "1.0.0"}, operation: OperationActivate,
		surface: pack.SurfaceAgents, intentRevision: 3, aliases: []receipt.SurfaceAlias{{Kind: "skill", ID: "z", Name: "z"}},
		readiness: readiness.ReadinessStatus{Configured: readiness.ReadinessFalse, Authorized: readiness.ReadinessUnknown, Usable: readiness.ReadinessUnknown}, conditions: []readiness.ReadinessCondition{{Type: readiness.ConditionRuntimeUsability, Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown, Reason: readiness.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "lifecycle-report/usable"}}}, pendingEvidence: []string{"z", "a"},
		blockers:            []pack.PlanBlocker{{Kind: pack.BlockerAlias, Subject: "z", Detail: "collision"}},
		pendingHumanActions: []string{"z", "a"}, phases: []PlanPhase{{Kind: ConsentReversibleLocal, Digest: "phase", ApprovalRequired: true,
			Actions: []ProjectionAction{{ID: "z"}, {ID: "a"}}}}}
	if plan.Disposition() != PlanMixed || plan.IntentRevision() != 3 {
		t.Fatalf("disposition=%s intent revision=%d", plan.Disposition(), plan.IntentRevision())
	}
	if plan.LifecycleContract().Compatibility != CompatibilityBlocked || plan.Readiness().Configured != readiness.ReadinessFalse {
		t.Fatalf("planned lifecycle facts: contract=%#v readiness=%#v", plan.LifecycleContract(), plan.Readiness())
	}
	if conditions := plan.Conditions(); len(conditions) != 1 || conditions[0].Value != readiness.ReadinessUnknown || conditions[0].Freshness.ValidityIdentity != "lifecycle-report/usable" {
		t.Fatalf("conditions lost from lifecycle plan: %#v", conditions)
	}
	if actions := plan.Phases()[0].Actions; !reflect.DeepEqual([]string{actions[0].ID, actions[1].ID}, []string{"z", "a"}) {
		t.Fatalf("phase actions = %#v", actions)
	}
	if selection := plan.CanonicalSelection(); selection.Mode != pack.SelectionAll || selection.Roots == nil {
		t.Fatalf("canonical selection = %#v", selection)
	}
}

func TestLifecycleReportRedactsSealedExternalHostContent(t *testing.T) {
	plan := ReconciliationPlan{pack: pack.Pack{ID: "p", Version: "1"}, phases: []PlanPhase{
		{Kind: ConsentReversibleLocal, Actions: []ProjectionAction{{ID: "instruction:x", Content: "foreign-document"}}},
		{Kind: ConsentExecutableExternal, Actions: []ProjectionAction{{ID: "hook:x", Consent: ConsentExecutableExternal, Content: "foreign-secret", Args: []string{"mcp", "add", "--env", "TOKEN=secret", "--env=OTHER=value"}, Description: "event=SessionStart command=example-tool"}}},
	}}
	var redacted []ProjectionAction
	for _, phase := range plan.Phases() {
		for _, action := range phase.Actions {
			redacted = append(redacted, RedactedAction(action))
		}
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "foreign-secret") || strings.Contains(string(encoded), "foreign-document") || strings.Contains(string(encoded), "TOKEN=secret") || strings.Contains(string(encoded), "OTHER=value") || !strings.Contains(string(encoded), "redacted") || !strings.Contains(string(encoded), "event=SessionStart command=example-tool") {
		t.Fatalf("report = %s", encoded)
	}
	cause := errors.New("apply failed for TOKEN=secret, OTHER=value, and foreign-document")
	safe := ReportSafeError(cause, &plan)
	if !errors.Is(safe, cause) || strings.Contains(safe.Error(), "secret") || strings.Contains(safe.Error(), "value") || strings.Contains(safe.Error(), "foreign-document") {
		t.Fatalf("safe error = %q", safe)
	}
}

func TestLifecycleReportRedactsOverlappingHostPathsDeterministically(t *testing.T) {
	action := ProjectionAction{
		Source:      "/tmp/packy/source",
		Target:      "/tmp/packy/source/target",
		Command:     "/tmp/packy/source/target/command",
		Description: "copy /tmp/packy/source to /tmp/packy/source/target with /tmp/packy/source/target/command",
	}
	const want = "copy <host-path>/source to <host-path>/target with <host-path>/command"
	for i := 0; i < 100; i++ {
		if got := RedactedAction(action).Description; got != want {
			t.Fatalf("redacted description changed on iteration %d: got %q, want %q", i, got, want)
		}
	}
}
