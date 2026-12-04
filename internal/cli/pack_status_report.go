package cli

import (
	"slices"
	"sort"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/failurecode"
)

const statusSchemaVersion = 15

type statusIntentReport struct {
	State     string                            `json:"state"`
	Active    *bool                             `json:"active"`
	Revision  *int                              `json:"revision"`
	Version   string                            `json:"version,omitempty"`
	Selection capabilitypack.ResourceSelection  `json:"selection"`
	Resources []capabilitypack.ResourceIdentity `json:"resources"`
}

type optionalAuthorityReport struct {
	ModeID    string                                `json:"mode_id"`
	Authority string                                `json:"authority"`
	State     capabilitypack.OptionalAuthorityState `json:"state"`
	Fallback  string                                `json:"fallback"`
}

type projectionSummaryReport struct {
	Verified  int `json:"verified"`
	Missing   int `json:"missing"`
	Drifted   int `json:"drifted"`
	Ambiguous int `json:"ambiguous"`
	Unmanaged int `json:"unmanaged"`
}

type projectionStatusReport struct {
	ID                  string                          `json:"id"`
	Target              string                          `json:"target"`
	Owner               string                          `json:"owner"`
	Health              capabilitypack.ProjectionHealth `json:"health"`
	ObservedFingerprint string                          `json:"observed_fingerprint"`
	DesiredFingerprint  string                          `json:"desired_fingerprint"`
}

type resourceSelectionStatusReport struct {
	Resource        capabilitypack.ResourceIdentity   `json:"resource"`
	Selected        bool                              `json:"selected"`
	Role            capabilitypack.ResourceRole       `json:"role"`
	DependencyChain []capabilitypack.ResourceIdentity `json:"dependency_chain"`
}

type resourceStatusReport struct {
	Resource        capabilitypack.ResourceIdentity     `json:"resource"`
	Role            capabilitypack.ResourceRole         `json:"role"`
	DependencyChain []capabilitypack.ResourceIdentity   `json:"dependency_chain"`
	Readiness       capabilitypack.ReadinessStatus      `json:"readiness"`
	Conditions      []capabilitypack.ReadinessCondition `json:"conditions"`
	Projections     projectionSummaryReport             `json:"projection_summary"`
	Blockers        []string                            `json:"blockers"`
}

type statusRequirementReport struct {
	Resource  *capabilitypack.ResourceIdentity `json:"resource,omitempty"`
	Readiness string                           `json:"readiness"`
	Satisfied bool                             `json:"satisfied"`
}

// packStatusOverviewEntry is one Pack/surface row of the global status
// overview. It carries no contract, resource selection, projection detail,
// evidence, or projection-integrity condition; those belong to the targeted
// report.
type packStatusOverviewEntry struct {
	Pack                string                                  `json:"pack"`
	PackVersion         string                                  `json:"pack_version"`
	Surface             capabilitypack.Surface                  `json:"surface"`
	Intent              statusIntentReport                      `json:"intent"`
	HistoricalEvidence  capabilitypack.HistoricalEvidenceStatus `json:"historical_evidence"`
	UpdateAvailable     bool                                    `json:"update_available"`
	Projections         projectionSummaryReport                 `json:"projection_summary"`
	Resources           []resourceStatusReport                  `json:"resources"`
	Readiness           capabilitypack.ReadinessStatus          `json:"readiness"`
	Conditions          []capabilitypack.ReadinessCondition     `json:"conditions"`
	OptionalAuthorities []optionalAuthorityReport               `json:"optional_authorities"`
	RuntimeModes        []capabilitypack.RuntimeModeResult      `json:"runtime_modes,omitempty"`
	ControlledCheck     capabilitypack.ControlledCheckStatus    `json:"controlled_check"`
	Blockers            []string                                `json:"blockers"`
	PendingHumanActions []string                                `json:"pending_human_actions"`
	ActivationRole      capabilitypack.ActivationRole           `json:"activation_role"`
	LifecycleState      capabilitypack.PackLifecycleState       `json:"lifecycle_state"`
}

type packStatusEntry struct {
	packStatusOverviewEntry
	Evidence           []string                          `json:"evidence"`
	ProjectionDetails  []projectionStatusReport          `json:"projection_details"`
	ResourceSelections []resourceSelectionStatusReport   `json:"resource_selections"`
	Contract           *capabilitypack.LifecycleContract `json:"contract"`
}

type packStatusOverviewReport struct {
	SchemaVersion int                       `json:"schema_version"`
	Report        string                    `json:"report"`
	Entries       []packStatusOverviewEntry `json:"entries"`
}

type packStatusReport struct {
	SchemaVersion int                      `json:"schema_version"`
	Report        string                   `json:"report"`
	Entries       []packStatusEntry        `json:"entries"`
	Focused       *resourceStatusReport    `json:"focused_resource,omitempty"`
	Requirement   *statusRequirementReport `json:"requirement,omitempty"`
	// Error is present exactly when an unmet --require fails the command.
	Error *failurecode.Error `json:"error,omitempty"`
}

// newPackStatusOverviewReport is the `pack-status-overview` document of
// `packy status --json`.
func newPackStatusOverviewReport(report capabilitypack.StatusReport) packStatusOverviewReport {
	entries := make([]packStatusOverviewEntry, 0, len(report.Entries))
	for _, entry := range sortedStatusEntries(report.Entries) {
		overview := jsonStatusOverviewEntry(entry)
		overview.Conditions = slices.DeleteFunc(overview.Conditions, isProjectionIntegrity)
		for i := range overview.Resources {
			overview.Resources[i].Conditions = slices.DeleteFunc(overview.Resources[i].Conditions, isProjectionIntegrity)
		}
		entries = append(entries, overview)
	}
	return packStatusOverviewReport{SchemaVersion: statusSchemaVersion, Report: "pack-status-overview", Entries: entries}
}

// newPackStatusReport is the `pack-status` document of
// `packy status PACK --surface HOST --json`.
func newPackStatusReport(report capabilitypack.StatusReport) packStatusReport {
	entries := make([]packStatusEntry, 0, len(report.Entries))
	for _, entry := range sortedStatusEntries(report.Entries) {
		var contract *capabilitypack.LifecycleContract
		if entry.HistoricalEvidence.Available {
			value := entry.Contract
			contract = &value
		}
		entries = append(entries, packStatusEntry{
			packStatusOverviewEntry: jsonStatusOverviewEntry(entry),
			Evidence:                sortedCopy(entry.Evidence),
			ProjectionDetails:       jsonProjectionDetails(entry.ProjectionDetails),
			ResourceSelections:      jsonResourceSelectionDetails(entry.ResourceSelections),
			Contract:                contract,
		})
	}
	result := packStatusReport{SchemaVersion: statusSchemaVersion, Report: "pack-status", Entries: entries}
	if report.Focused != nil {
		focused := jsonResourceStatus(*report.Focused)
		result.Focused = &focused
	}
	if report.Requirement != nil {
		requirement := &statusRequirementReport{Readiness: report.Requirement.Readiness, Satisfied: report.Requirement.Satisfied}
		if report.Requirement.Resource.Kind != "" {
			resource := report.Requirement.Resource
			requirement.Resource = &resource
		}
		result.Requirement = requirement
	}
	return result
}

func sortedStatusEntries(values []capabilitypack.StatusEntry) []capabilitypack.StatusEntry {
	result := append([]capabilitypack.StatusEntry{}, values...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Pack.ID != result[j].Pack.ID {
			return result[i].Pack.ID < result[j].Pack.ID
		}
		return result[i].Surface < result[j].Surface
	})
	return result
}

func jsonStatusOverviewEntry(entry capabilitypack.StatusEntry) packStatusOverviewEntry {
	intent := statusIntentReport{State: "absent", Resources: []capabilitypack.ResourceIdentity{}, Selection: capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll, Roots: []capabilitypack.ResourceIdentity{}}}
	if entry.IntentPresent {
		active, revision := entry.Intent.Active, entry.Intent.Revision
		intent = statusIntentReport{State: "known", Active: &active, Revision: &revision, Version: entry.Intent.Version, Selection: entry.Intent.CanonicalSelection(), Resources: append([]capabilitypack.ResourceIdentity{}, entry.Intent.Resources...)}
	}
	return packStatusOverviewEntry{
		Pack: entry.Pack.ID, PackVersion: entry.Pack.Version, Surface: entry.Surface,
		HistoricalEvidence: entry.HistoricalEvidence, Intent: intent, UpdateAvailable: entry.UpdateAvailable, Projections: projectionSummaryReport{Verified: entry.Projections.Verified, Missing: entry.Projections.Missing, Drifted: entry.Projections.Drifted, Ambiguous: entry.Projections.Ambiguous, Unmanaged: entry.Projections.Unmanaged},
		Readiness:           entry.Readiness,
		Conditions:          append([]capabilitypack.ReadinessCondition{}, entry.Conditions...),
		OptionalAuthorities: jsonOptionalAuthorities(entry.OptionalAuthorities),
		RuntimeModes:        sortedRuntimeModes(entry.RuntimeModes),
		ControlledCheck:     entry.ControlledCheck,
		Resources:           jsonResourceStatuses(entry.Resources),
		Blockers:            sortedCopy(entry.Blockers), PendingHumanActions: sortedCopy(entry.PendingHumanActions),
		ActivationRole: statusActivationRole(entry), LifecycleState: normalizedLifecycleState(entry),
	}
}

func isProjectionIntegrity(condition capabilitypack.ReadinessCondition) bool {
	return condition.Type == capabilitypack.ConditionProjectionIntegrity
}

func normalizedLifecycleState(entry capabilitypack.StatusEntry) capabilitypack.PackLifecycleState {
	if entry.LifecycleState != "" {
		return entry.LifecycleState
	}
	if entry.IntentPresent && entry.Intent.Active {
		return capabilitypack.PackLifecycleActive
	}
	return capabilitypack.PackLifecycleInactiveClean
}

func statusActivationRole(entry capabilitypack.StatusEntry) capabilitypack.ActivationRole {
	if !entry.IntentPresent || !entry.Intent.Active {
		return capabilitypack.ActivationInactive
	}
	return entry.ActivationRole
}

func jsonResourceStatuses(values []capabilitypack.ResourceStatus) []resourceStatusReport {
	result := make([]resourceStatusReport, 0, len(values))
	for _, value := range values {
		result = append(result, jsonResourceStatus(value))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func jsonResourceStatus(value capabilitypack.ResourceStatus) resourceStatusReport {
	return resourceStatusReport{
		Resource: value.Resource, Role: value.Role, DependencyChain: append([]capabilitypack.ResourceIdentity{}, value.DependencyChain...),
		Readiness: value.Readiness, Conditions: append([]capabilitypack.ReadinessCondition{}, value.Conditions...),
		Projections: projectionSummaryReport{Verified: value.Projections.Verified, Missing: value.Projections.Missing, Drifted: value.Projections.Drifted, Ambiguous: value.Projections.Ambiguous, Unmanaged: value.Projections.Unmanaged},
		Blockers:    sortedCopy(value.Blockers),
	}
}

func jsonResourceSelectionDetails(values []capabilitypack.ResourceSelectionStatus) []resourceSelectionStatusReport {
	result := make([]resourceSelectionStatusReport, 0, len(values))
	for _, value := range values {
		result = append(result, resourceSelectionStatusReport{
			Resource: value.Resource, Selected: value.Selected, Role: value.Role,
			DependencyChain: append([]capabilitypack.ResourceIdentity{}, value.DependencyChain...),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func jsonOptionalAuthorities(values []capabilitypack.OptionalAuthorityObservation) []optionalAuthorityReport {
	result := make([]optionalAuthorityReport, 0, len(values))
	for _, value := range values {
		result = append(result, optionalAuthorityReport{
			ModeID: value.ModeID, Authority: value.Authority, State: value.State, Fallback: value.Fallback,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ModeID != result[j].ModeID {
			return result[i].ModeID < result[j].ModeID
		}
		return result[i].Authority < result[j].Authority
	})
	return result
}

func jsonProjectionDetails(values []capabilitypack.ProjectionStatus) []projectionStatusReport {
	result := make([]projectionStatusReport, 0, len(values))
	for _, value := range values {
		result = append(result, projectionStatusReport{ID: value.ID, Target: value.Target, Owner: value.Owner, Health: value.Health,
			ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func sortedRuntimeModes(values []capabilitypack.RuntimeModeResult) []capabilitypack.RuntimeModeResult {
	result := slices.Clone(values)
	sort.Slice(result, func(i, j int) bool {
		return result[i].ResourceID+"\x00"+result[i].ModeID < result[j].ResourceID+"\x00"+result[j].ModeID
	})
	return result
}

func sortedCopy(values []string) []string {
	result := append([]string{}, values...)
	sort.Strings(result)
	return result
}
