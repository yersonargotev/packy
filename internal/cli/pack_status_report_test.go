package cli

import (
	"reflect"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
)

func TestStatusJSONDistinguishesObservedFalseFromUnknownAndSorts(t *testing.T) {
	knownFalse := capabilitypack.StatusEntry{Pack: capabilitypack.Pack{ID: "z", Version: "1"}, Surface: capabilitypack.SurfaceAgents, IntentPresent: true, Intent: capabilitypack.IntentStatus{Revision: 2}, Readiness: capabilitypack.ReadinessStatus{Configured: capabilitypack.ReadinessTrue, Authorized: capabilitypack.ReadinessFalse, Usable: capabilitypack.ReadinessUnknown}, OptionalAuthorities: []capabilitypack.OptionalAuthorityObservation{
		{ModeID: "shipping", Authority: "deploy", State: capabilitypack.OptionalAuthorityUnavailable, Fallback: "none"},
		{ModeID: "browser", Authority: "network", State: capabilitypack.OptionalAuthorityAvailable, Fallback: "static evidence"},
		{ModeID: "browser", Authority: "browser", State: capabilitypack.OptionalAuthorityUnknown, Fallback: "static evidence"},
	}, Conditions: []capabilitypack.ReadinessCondition{{Type: capabilitypack.ConditionRuntimeUsability, Dimension: capabilitypack.ReadinessUsable, Value: capabilitypack.ReadinessUnknown, Reason: capabilitypack.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: capabilitypack.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "z/usable"}}}, Blockers: []string{"z", "a"}, Evidence: nil, PendingHumanActions: []string{"reload", "login"}}
	unknown := capabilitypack.StatusEntry{Pack: capabilitypack.Pack{ID: "a", Version: "1"}, Surface: capabilitypack.SurfaceClaude, Readiness: capabilitypack.ReadinessStatus{Configured: capabilitypack.ReadinessTrue, Authorized: capabilitypack.ReadinessUnknown, Usable: capabilitypack.ReadinessUnknown}}
	report := newPackStatusOverviewReport(capabilitypack.StatusReport{Entries: []capabilitypack.StatusEntry{knownFalse, unknown}})
	if report.SchemaVersion != statusSchemaVersion {
		t.Fatalf("status schema version = %d", report.SchemaVersion)
	}
	if report.Entries[0].Pack != "a" || report.Entries[1].Pack != "z" {
		t.Fatalf("entries not sorted: %#v", report.Entries)
	}
	entry := report.Entries[1]
	if entry.Intent.State != "known" || entry.Intent.Active == nil || *entry.Intent.Active || entry.Readiness.Authorized != capabilitypack.ReadinessFalse {
		t.Fatalf("observed false lost: %#v", entry)
	}
	if entry.Readiness.Usable != capabilitypack.ReadinessUnknown {
		t.Fatalf("unknown lost: %#v", entry.Readiness.Usable)
	}
	if len(entry.Conditions) != 1 || entry.Conditions[0].Value != capabilitypack.ReadinessUnknown || entry.Conditions[0].Freshness.ValidityIdentity != "z/usable" {
		t.Fatalf("conditions lost: %#v", entry.Conditions)
	}
	wantAuthorities := []optionalAuthorityReport{
		{ModeID: "browser", Authority: "browser", State: capabilitypack.OptionalAuthorityUnknown, Fallback: "static evidence"},
		{ModeID: "browser", Authority: "network", State: capabilitypack.OptionalAuthorityAvailable, Fallback: "static evidence"},
		{ModeID: "shipping", Authority: "deploy", State: capabilitypack.OptionalAuthorityUnavailable, Fallback: "none"},
	}
	if !reflect.DeepEqual(entry.OptionalAuthorities, wantAuthorities) {
		t.Fatalf("optional authorities = %#v, want %#v", entry.OptionalAuthorities, wantAuthorities)
	}
	if entry.Readiness.Authorized != capabilitypack.ReadinessFalse {
		t.Fatalf("optional authority availability changed readiness authorization: %#v", entry.Readiness)
	}
	if !reflect.DeepEqual(entry.Blockers, []string{"a", "z"}) || !reflect.DeepEqual(entry.PendingHumanActions, []string{"login", "reload"}) {
		t.Fatalf("arrays not deterministic/non-null: %#v", entry)
	}
}

func TestStatusJSONCarriesFocusedResourceReadinessAndRequirement(t *testing.T) {
	resource := capabilitypack.ResourceStatus{
		Resource: capabilitypack.ResourceIdentity{Kind: "skill", ID: "shared"}, Role: capabilitypack.ResourceRoleDependency,
		DependencyChain: []capabilitypack.ResourceIdentity{{Kind: "command", ID: "ship"}, {Kind: "skill", ID: "shared"}},
		Readiness:       capabilitypack.ReadinessStatus{Configured: capabilitypack.ReadinessTrue, Authorized: capabilitypack.ReadinessTrue, Usable: capabilitypack.ReadinessUnknown}, Conditions: []capabilitypack.ReadinessCondition{{Type: capabilitypack.ConditionRuntimeUsability, Dimension: capabilitypack.ReadinessUsable, Value: capabilitypack.ReadinessUnknown, Reason: capabilitypack.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: capabilitypack.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "shared/usable"}}},
		Projections: capabilitypack.ProjectionSummary{Verified: 1}, Blockers: []string{},
	}
	report := newPackStatusReport(capabilitypack.StatusReport{
		Entries: []capabilitypack.StatusEntry{{Pack: capabilitypack.Pack{ID: "app"}, Surface: capabilitypack.SurfaceAgents, Resources: []capabilitypack.ResourceStatus{resource}}},
		Focused: &resource, Requirement: &capabilitypack.StatusRequirement{Resource: resource.Resource, Readiness: "usable", Satisfied: false},
	})
	if report.SchemaVersion != statusSchemaVersion || report.Focused == nil || report.Focused.Resource != resource.Resource || report.Focused.Readiness.Usable != capabilitypack.ReadinessUnknown {
		t.Fatalf("focused JSON = %#v", report)
	}
	if report.Requirement == nil || report.Requirement.Satisfied || report.Requirement.Readiness != "usable" {
		t.Fatalf("requirement JSON = %#v", report.Requirement)
	}
	if len(report.Entries[0].Resources) != 1 || report.Entries[0].Resources[0].Blockers == nil {
		t.Fatalf("resource JSON = %#v", report.Entries[0].Resources)
	}
	if !reflect.DeepEqual(report.Focused.Conditions, resource.Conditions) || !reflect.DeepEqual(report.Entries[0].Resources[0].Conditions, resource.Conditions) {
		t.Fatalf("resource conditions lost: focused=%#v resources=%#v", report.Focused.Conditions, report.Entries[0].Resources[0].Conditions)
	}
	packRequirement := newPackStatusReport(capabilitypack.StatusReport{
		Entries:     []capabilitypack.StatusEntry{{Pack: capabilitypack.Pack{ID: "app"}, Surface: capabilitypack.SurfaceAgents}},
		Requirement: &capabilitypack.StatusRequirement{Readiness: "usable", Satisfied: false},
	})
	if packRequirement.Requirement == nil || packRequirement.Requirement.Resource != nil {
		t.Fatalf("Pack requirement JSON invented a resource: %#v", packRequirement.Requirement)
	}
}

func TestStatusJSONPreservesUnobservableExternalRequirementReason(t *testing.T) {
	condition := capabilitypack.ReadinessCondition{
		Type: capabilitypack.ConditionExternalRequirement, Dimension: capabilitypack.ReadinessUsable, Value: capabilitypack.ReadinessUnknown,
		Reason: capabilitypack.ReasonRequirementUnobservable, Message: "external requirement example-tool cannot be observed",
		Evidence: []string{"executable:example-tool"}, Freshness: capabilitypack.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "external-tool/requirement"},
	}
	report := newPackStatusOverviewReport(capabilitypack.StatusReport{Entries: []capabilitypack.StatusEntry{{Pack: capabilitypack.Pack{ID: "external-tool", Version: "1"}, Surface: capabilitypack.SurfaceAgents, Conditions: []capabilitypack.ReadinessCondition{condition}}}})
	if len(report.Entries) != 1 || len(report.Entries[0].Conditions) != 1 || report.Entries[0].Conditions[0].Reason != capabilitypack.ReasonRequirementUnobservable {
		t.Fatalf("condition reason lost: %#v", report.Entries)
	}
}

func TestStatusJSONOverviewOmitsEvidenceAndProjectionIntegrityThatTargetedKeeps(t *testing.T) {
	integrity := capabilitypack.ReadinessCondition{Type: capabilitypack.ConditionProjectionIntegrity, Dimension: capabilitypack.ReadinessConfigured, Value: capabilitypack.ReadinessTrue, Reason: capabilitypack.ReasonProjectionVerified, Message: "projection verified", Evidence: []string{"projection:skill:app"}, Freshness: capabilitypack.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "app/configured"}}
	runtime := capabilitypack.ReadinessCondition{Type: capabilitypack.ConditionRuntimeUsability, Dimension: capabilitypack.ReadinessUsable, Value: capabilitypack.ReadinessUnknown, Reason: capabilitypack.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: capabilitypack.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "app/usable"}}
	all := []capabilitypack.ReadinessCondition{integrity, runtime}
	report := capabilitypack.StatusReport{Entries: []capabilitypack.StatusEntry{{
		Pack: capabilitypack.Pack{ID: "app", Version: "1"}, Surface: capabilitypack.SurfaceAgents, Conditions: all, Evidence: []string{"z", "a"},
		Resources: []capabilitypack.ResourceStatus{{Resource: capabilitypack.ResourceIdentity{Kind: "skill", ID: "app"}, Conditions: all}},
	}}}

	overview := newPackStatusOverviewReport(report).Entries[0]
	want := []capabilitypack.ReadinessCondition{runtime}
	if !reflect.DeepEqual(overview.Conditions, want) || !reflect.DeepEqual(overview.Resources[0].Conditions, want) {
		t.Fatalf("overview conditions: entry=%#v resource=%#v", overview.Conditions, overview.Resources[0].Conditions)
	}

	targeted := newPackStatusReport(report).Entries[0]
	if !reflect.DeepEqual(targeted.Conditions, all) || !reflect.DeepEqual(targeted.Resources[0].Conditions, all) {
		t.Fatalf("targeted conditions: entry=%#v resource=%#v", targeted.Conditions, targeted.Resources[0].Conditions)
	}
	if !reflect.DeepEqual(targeted.Evidence, []string{"a", "z"}) {
		t.Fatalf("targeted evidence = %#v", targeted.Evidence)
	}
}
