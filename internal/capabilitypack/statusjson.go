package capabilitypack

import (
	"slices"
	"sort"

	"github.com/yersonargotev/packy/internal/failurecode"
)

const StatusSchemaVersion = 15

type JSONIntent struct {
	State     string             `json:"state"`
	Active    *bool              `json:"active"`
	Revision  *int               `json:"revision"`
	Version   string             `json:"version,omitempty"`
	Selection ResourceSelection  `json:"selection"`
	Resources []ResourceIdentity `json:"resources"`
}

type JSONReadiness = ReadinessStatus

type JSONOptionalAuthority struct {
	ModeID    string                 `json:"mode_id"`
	Authority string                 `json:"authority"`
	State     OptionalAuthorityState `json:"state"`
	Fallback  string                 `json:"fallback"`
}

type JSONProjectionSummary struct {
	Verified  int `json:"verified"`
	Missing   int `json:"missing"`
	Drifted   int `json:"drifted"`
	Ambiguous int `json:"ambiguous"`
	Unmanaged int `json:"unmanaged"`
}

type JSONProjectionStatus struct {
	ID                  string           `json:"id"`
	Target              string           `json:"target"`
	Owner               string           `json:"owner"`
	Health              ProjectionHealth `json:"health"`
	ObservedFingerprint string           `json:"observed_fingerprint"`
	DesiredFingerprint  string           `json:"desired_fingerprint"`
}

type JSONResourceSelectionStatus struct {
	Resource        ResourceIdentity   `json:"resource"`
	Selected        bool               `json:"selected"`
	Role            ResourceRole       `json:"role"`
	DependencyChain []ResourceIdentity `json:"dependency_chain"`
}

type JSONResourceStatus struct {
	Resource        ResourceIdentity      `json:"resource"`
	Role            ResourceRole          `json:"role"`
	DependencyChain []ResourceIdentity    `json:"dependency_chain"`
	Readiness       JSONReadiness         `json:"readiness"`
	Conditions      []ReadinessCondition  `json:"conditions"`
	Projections     JSONProjectionSummary `json:"projection_summary"`
	Blockers        []string              `json:"blockers"`
}

type JSONStatusRequirement struct {
	Resource  *ResourceIdentity `json:"resource,omitempty"`
	Readiness string            `json:"readiness"`
	Satisfied bool              `json:"satisfied"`
}

// JSONStatusOverviewEntry is one Pack/surface row of the global status
// overview. It carries no contract, resource selection, projection detail,
// evidence, or projection-integrity condition; those belong to the targeted
// report.
type JSONStatusOverviewEntry struct {
	Pack                string                   `json:"pack"`
	PackVersion         string                   `json:"pack_version"`
	Surface             Surface                  `json:"surface"`
	Intent              JSONIntent               `json:"intent"`
	HistoricalEvidence  HistoricalEvidenceStatus `json:"historical_evidence"`
	UpdateAvailable     bool                     `json:"update_available"`
	Projections         JSONProjectionSummary    `json:"projection_summary"`
	Resources           []JSONResourceStatus     `json:"resources"`
	Readiness           JSONReadiness            `json:"readiness"`
	Conditions          []ReadinessCondition     `json:"conditions"`
	OptionalAuthorities []JSONOptionalAuthority  `json:"optional_authorities"`
	RuntimeModes        []RuntimeModeResult      `json:"runtime_modes,omitempty"`
	ControlledCheck     ControlledCheckStatus    `json:"controlled_check"`
	Blockers            []string                 `json:"blockers"`
	PendingHumanActions []string                 `json:"pending_human_actions"`
	ActivationRole      ActivationRole           `json:"activation_role"`
	LifecycleState      PackLifecycleState       `json:"lifecycle_state"`
}

type JSONStatusEntry struct {
	JSONStatusOverviewEntry
	Evidence           []string                      `json:"evidence"`
	ProjectionDetails  []JSONProjectionStatus        `json:"projection_details"`
	ResourceSelections []JSONResourceSelectionStatus `json:"resource_selections"`
	Contract           *LifecycleContract            `json:"contract"`
}

type JSONStatusOverviewReport struct {
	SchemaVersion int                       `json:"schema_version"`
	Report        string                    `json:"report"`
	Entries       []JSONStatusOverviewEntry `json:"entries"`
}

type JSONStatusReport struct {
	SchemaVersion int                    `json:"schema_version"`
	Report        string                 `json:"report"`
	Entries       []JSONStatusEntry      `json:"entries"`
	Focused       *JSONResourceStatus    `json:"focused_resource,omitempty"`
	Requirement   *JSONStatusRequirement `json:"requirement,omitempty"`
	// Error is present exactly when an unmet --require fails the command.
	Error *failurecode.Error `json:"error,omitempty"`
}

// JSONOverviewReport is the `pack-status-overview` document of `packy status --json`.
func (report StatusReport) JSONOverviewReport() JSONStatusOverviewReport {
	entries := make([]JSONStatusOverviewEntry, 0, len(report.Entries))
	for _, entry := range sortedStatusEntries(report.Entries) {
		overview := jsonStatusOverviewEntry(entry)
		overview.Conditions = slices.DeleteFunc(overview.Conditions, isProjectionIntegrity)
		for i := range overview.Resources {
			overview.Resources[i].Conditions = slices.DeleteFunc(overview.Resources[i].Conditions, isProjectionIntegrity)
		}
		entries = append(entries, overview)
	}
	return JSONStatusOverviewReport{SchemaVersion: StatusSchemaVersion, Report: "pack-status-overview", Entries: entries}
}

// JSONTargetedReport is the `pack-status` document of `packy status PACK --surface HOST --json`.
func (report StatusReport) JSONTargetedReport() JSONStatusReport {
	entries := make([]JSONStatusEntry, 0, len(report.Entries))
	for _, entry := range sortedStatusEntries(report.Entries) {
		var contract *LifecycleContract
		if entry.HistoricalEvidence.Available {
			value := entry.Contract
			contract = &value
		}
		entries = append(entries, JSONStatusEntry{
			JSONStatusOverviewEntry: jsonStatusOverviewEntry(entry),
			Evidence:                sortedCopy(entry.Evidence),
			ProjectionDetails:       jsonProjectionDetails(entry.ProjectionDetails),
			ResourceSelections:      jsonResourceSelectionDetails(entry.ResourceSelections),
			Contract:                contract,
		})
	}
	result := JSONStatusReport{SchemaVersion: StatusSchemaVersion, Report: "pack-status", Entries: entries}
	if report.Focused != nil {
		focused := jsonResourceStatus(*report.Focused)
		result.Focused = &focused
	}
	if report.Requirement != nil {
		requirement := &JSONStatusRequirement{Readiness: report.Requirement.Readiness, Satisfied: report.Requirement.Satisfied}
		if report.Requirement.Resource.Kind != "" {
			resource := report.Requirement.Resource
			requirement.Resource = &resource
		}
		result.Requirement = requirement
	}
	return result
}

func sortedStatusEntries(values []StatusEntry) []StatusEntry {
	result := append([]StatusEntry{}, values...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Pack.ID != result[j].Pack.ID {
			return result[i].Pack.ID < result[j].Pack.ID
		}
		return result[i].Surface < result[j].Surface
	})
	return result
}

func jsonStatusOverviewEntry(entry StatusEntry) JSONStatusOverviewEntry {
	intent := JSONIntent{State: "absent", Resources: []ResourceIdentity{}, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}
	if entry.IntentPresent {
		active, revision := entry.Intent.Active, entry.Intent.Revision
		selection, _ := canonicalSelection(entry.Intent.Selection)
		intent = JSONIntent{State: "known", Active: &active, Revision: &revision, Version: entry.Intent.Version, Selection: selection, Resources: append([]ResourceIdentity{}, entry.Intent.Resources...)}
	}
	return JSONStatusOverviewEntry{
		Pack: entry.Pack.ID, PackVersion: entry.Pack.Version, Surface: entry.Surface,
		HistoricalEvidence: entry.HistoricalEvidence, Intent: intent, UpdateAvailable: entry.UpdateAvailable, Projections: JSONProjectionSummary{Verified: entry.Projections.Verified, Missing: entry.Projections.Missing, Drifted: entry.Projections.Drifted, Ambiguous: entry.Projections.Ambiguous, Unmanaged: entry.Projections.Unmanaged},
		Readiness:           entry.Readiness,
		Conditions:          append([]ReadinessCondition{}, entry.Conditions...),
		OptionalAuthorities: jsonOptionalAuthorities(entry.OptionalAuthorities),
		RuntimeModes:        sortedRuntimeModeResults(entry.RuntimeModes),
		ControlledCheck:     entry.ControlledCheck,
		Resources:           jsonResourceStatuses(entry.Resources),
		Blockers:            sortedCopy(entry.Blockers), PendingHumanActions: sortedCopy(entry.PendingHumanActions),
		ActivationRole: statusActivationRole(entry), LifecycleState: normalizedLifecycleState(entry),
	}
}

func isProjectionIntegrity(condition ReadinessCondition) bool {
	return condition.Type == ConditionProjectionIntegrity
}

func normalizedLifecycleState(entry StatusEntry) PackLifecycleState {
	if entry.LifecycleState != "" {
		return entry.LifecycleState
	}
	if entry.IntentPresent && entry.Intent.Active {
		return PackLifecycleActive
	}
	return PackLifecycleInactiveClean
}

func statusActivationRole(entry StatusEntry) ActivationRole {
	if !entry.IntentPresent || !entry.Intent.Active {
		return ActivationInactive
	}
	return entry.ActivationRole
}

func jsonResourceStatuses(values []ResourceStatus) []JSONResourceStatus {
	result := make([]JSONResourceStatus, 0, len(values))
	for _, value := range values {
		result = append(result, jsonResourceStatus(value))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func jsonResourceStatus(value ResourceStatus) JSONResourceStatus {
	return JSONResourceStatus{
		Resource: value.Resource, Role: value.Role, DependencyChain: append([]ResourceIdentity{}, value.DependencyChain...),
		Readiness: value.Readiness, Conditions: append([]ReadinessCondition{}, value.Conditions...),
		Projections: JSONProjectionSummary{Verified: value.Projections.Verified, Missing: value.Projections.Missing, Drifted: value.Projections.Drifted, Ambiguous: value.Projections.Ambiguous, Unmanaged: value.Projections.Unmanaged},
		Blockers:    sortedCopy(value.Blockers),
	}
}

func jsonResourceSelectionDetails(values []ResourceSelectionStatus) []JSONResourceSelectionStatus {
	result := make([]JSONResourceSelectionStatus, 0, len(values))
	for _, value := range values {
		result = append(result, JSONResourceSelectionStatus{
			Resource: value.Resource, Selected: value.Selected, Role: value.Role,
			DependencyChain: append([]ResourceIdentity{}, value.DependencyChain...),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func jsonOptionalAuthorities(values []OptionalAuthorityObservation) []JSONOptionalAuthority {
	result := make([]JSONOptionalAuthority, 0, len(values))
	for _, value := range values {
		result = append(result, JSONOptionalAuthority{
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

func jsonProjectionDetails(values []ProjectionStatus) []JSONProjectionStatus {
	result := make([]JSONProjectionStatus, 0, len(values))
	for _, value := range values {
		result = append(result, JSONProjectionStatus{ID: value.ID, Target: value.Target, Owner: value.Owner, Health: value.Health,
			ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func sortedCopy(values []string) []string {
	result := append([]string{}, values...)
	sort.Strings(result)
	return result
}
