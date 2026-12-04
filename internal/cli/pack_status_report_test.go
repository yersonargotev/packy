package cli

import (
	"reflect"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
)

func TestStatusJSONDistinguishesObservedFalseFromUnknownAndSorts(t *testing.T) {
	knownFalse := lifecycle.StatusEntry{Pack: pack.Pack{ID: "z", Version: "1"}, Surface: pack.SurfaceAgents, IntentPresent: true, Intent: lifecycle.IntentStatus{Revision: 2}, Readiness: readiness.ReadinessStatus{Configured: readiness.ReadinessTrue, Authorized: readiness.ReadinessFalse, Usable: readiness.ReadinessUnknown}, OptionalAuthorities: []readiness.OptionalAuthorityObservation{
		{ModeID: "shipping", Authority: "deploy", State: readiness.OptionalAuthorityUnavailable, Fallback: "none"},
		{ModeID: "browser", Authority: "network", State: readiness.OptionalAuthorityAvailable, Fallback: "static evidence"},
		{ModeID: "browser", Authority: "browser", State: readiness.OptionalAuthorityUnknown, Fallback: "static evidence"},
	}, Conditions: []readiness.ReadinessCondition{{Type: readiness.ConditionRuntimeUsability, Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown, Reason: readiness.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "z/usable"}}}, Blockers: []string{"z", "a"}, Evidence: nil, PendingHumanActions: []string{"reload", "login"}}
	unknown := lifecycle.StatusEntry{Pack: pack.Pack{ID: "a", Version: "1"}, Surface: pack.SurfaceClaude, Readiness: readiness.ReadinessStatus{Configured: readiness.ReadinessTrue, Authorized: readiness.ReadinessUnknown, Usable: readiness.ReadinessUnknown}}
	report := newPackStatusOverviewReport(lifecycle.StatusReport{Entries: []lifecycle.StatusEntry{knownFalse, unknown}})
	if report.SchemaVersion != statusSchemaVersion {
		t.Fatalf("status schema version = %d", report.SchemaVersion)
	}
	if report.Entries[0].Pack != "a" || report.Entries[1].Pack != "z" {
		t.Fatalf("entries not sorted: %#v", report.Entries)
	}
	entry := report.Entries[1]
	if entry.Intent.State != "known" || entry.Intent.Active == nil || *entry.Intent.Active || entry.Readiness.Authorized != readiness.ReadinessFalse {
		t.Fatalf("observed false lost: %#v", entry)
	}
	if entry.Readiness.Usable != readiness.ReadinessUnknown {
		t.Fatalf("unknown lost: %#v", entry.Readiness.Usable)
	}
	if len(entry.Conditions) != 1 || entry.Conditions[0].Value != readiness.ReadinessUnknown || entry.Conditions[0].Freshness.ValidityIdentity != "z/usable" {
		t.Fatalf("conditions lost: %#v", entry.Conditions)
	}
	wantAuthorities := []optionalAuthorityReport{
		{ModeID: "browser", Authority: "browser", State: readiness.OptionalAuthorityUnknown, Fallback: "static evidence"},
		{ModeID: "browser", Authority: "network", State: readiness.OptionalAuthorityAvailable, Fallback: "static evidence"},
		{ModeID: "shipping", Authority: "deploy", State: readiness.OptionalAuthorityUnavailable, Fallback: "none"},
	}
	if !reflect.DeepEqual(entry.OptionalAuthorities, wantAuthorities) {
		t.Fatalf("optional authorities = %#v, want %#v", entry.OptionalAuthorities, wantAuthorities)
	}
	if entry.Readiness.Authorized != readiness.ReadinessFalse {
		t.Fatalf("optional authority availability changed readiness authorization: %#v", entry.Readiness)
	}
	if !reflect.DeepEqual(entry.Blockers, []string{"a", "z"}) || !reflect.DeepEqual(entry.PendingHumanActions, []string{"login", "reload"}) {
		t.Fatalf("arrays not deterministic/non-null: %#v", entry)
	}
}

func TestStatusJSONCarriesFocusedResourceReadinessAndRequirement(t *testing.T) {
	resource := lifecycle.ResourceStatus{
		Resource: pack.ResourceIdentity{Kind: "skill", ID: "shared"}, Role: pack.ResourceRoleDependency,
		DependencyChain: []pack.ResourceIdentity{{Kind: "command", ID: "ship"}, {Kind: "skill", ID: "shared"}},
		Readiness:       readiness.ReadinessStatus{Configured: readiness.ReadinessTrue, Authorized: readiness.ReadinessTrue, Usable: readiness.ReadinessUnknown}, Conditions: []readiness.ReadinessCondition{{Type: readiness.ConditionRuntimeUsability, Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown, Reason: readiness.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "shared/usable"}}},
		Projections: lifecycle.ProjectionSummary{Verified: 1}, Blockers: []string{},
	}
	report := newPackStatusReport(lifecycle.StatusReport{
		Entries: []lifecycle.StatusEntry{{Pack: pack.Pack{ID: "app"}, Surface: pack.SurfaceAgents, Resources: []lifecycle.ResourceStatus{resource}}},
		Focused: &resource, Requirement: &lifecycle.StatusRequirement{Resource: resource.Resource, Readiness: "usable", Satisfied: false},
	})
	if report.SchemaVersion != statusSchemaVersion || report.Focused == nil || report.Focused.Resource != resource.Resource || report.Focused.Readiness.Usable != readiness.ReadinessUnknown {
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
	packRequirement := newPackStatusReport(lifecycle.StatusReport{
		Entries:     []lifecycle.StatusEntry{{Pack: pack.Pack{ID: "app"}, Surface: pack.SurfaceAgents}},
		Requirement: &lifecycle.StatusRequirement{Readiness: "usable", Satisfied: false},
	})
	if packRequirement.Requirement == nil || packRequirement.Requirement.Resource != nil {
		t.Fatalf("Pack requirement JSON invented a resource: %#v", packRequirement.Requirement)
	}
}

func TestStatusJSONPreservesUnobservableExternalRequirementReason(t *testing.T) {
	condition := readiness.ReadinessCondition{
		Type: readiness.ConditionExternalRequirement, Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown,
		Reason: readiness.ReasonRequirementUnobservable, Message: "external requirement example-tool cannot be observed",
		Evidence: []string{"executable:example-tool"}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "external-tool/requirement"},
	}
	report := newPackStatusOverviewReport(lifecycle.StatusReport{Entries: []lifecycle.StatusEntry{{Pack: pack.Pack{ID: "external-tool", Version: "1"}, Surface: pack.SurfaceAgents, Conditions: []readiness.ReadinessCondition{condition}}}})
	if len(report.Entries) != 1 || len(report.Entries[0].Conditions) != 1 || report.Entries[0].Conditions[0].Reason != readiness.ReasonRequirementUnobservable {
		t.Fatalf("condition reason lost: %#v", report.Entries)
	}
}

func TestStatusJSONOverviewOmitsEvidenceAndProjectionIntegrityThatTargetedKeeps(t *testing.T) {
	integrity := readiness.ReadinessCondition{Type: readiness.ConditionProjectionIntegrity, Dimension: readiness.ReadinessConfigured, Value: readiness.ReadinessTrue, Reason: readiness.ReasonProjectionVerified, Message: "projection verified", Evidence: []string{"projection:skill:app"}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "app/configured"}}
	runtime := readiness.ReadinessCondition{Type: readiness.ConditionRuntimeUsability, Dimension: readiness.ReadinessUsable, Value: readiness.ReadinessUnknown, Reason: readiness.ReasonRuntimeUnobservable, Message: "runtime usability cannot be observed", Evidence: []string{}, Freshness: readiness.ReadinessFreshness{ObservedAt: "2026-08-09T00:00:00Z", ValidityIdentity: "app/usable"}}
	all := []readiness.ReadinessCondition{integrity, runtime}
	report := lifecycle.StatusReport{Entries: []lifecycle.StatusEntry{{
		Pack: pack.Pack{ID: "app", Version: "1"}, Surface: pack.SurfaceAgents, Conditions: all, Evidence: []string{"z", "a"},
		Resources: []lifecycle.ResourceStatus{{Resource: pack.ResourceIdentity{Kind: "skill", ID: "app"}, Conditions: all}},
	}}}

	overview := newPackStatusOverviewReport(report).Entries[0]
	want := []readiness.ReadinessCondition{runtime}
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
