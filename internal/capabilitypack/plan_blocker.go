package capabilitypack

import "sort"

type BlockerKind string

type PlanBlocker struct {
	Kind        BlockerKind `json:"kind"`
	Subject     string      `json:"subject"`
	Detail      string      `json:"detail"`
	Remediation string      `json:"remediation"`
	// RemediationCommand is the exact packy command that resolves the blocker.
	RemediationCommand string `json:"remediation_command,omitempty"`
}

func (b PlanBlocker) detailWithRemediation() string {
	return b.Detail + "; " + b.Remediation
}

func sortBlockers(values []PlanBlocker) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Kind != values[j].Kind {
			return values[i].Kind < values[j].Kind
		}
		if values[i].Subject != values[j].Subject {
			return values[i].Subject < values[j].Subject
		}
		if values[i].Detail != values[j].Detail {
			return values[i].Detail < values[j].Detail
		}
		return values[i].Remediation < values[j].Remediation
	})
}

const (
	BlockerIncompatibleContribution BlockerKind = "incompatible-contribution"
	BlockerOwnership                BlockerKind = "ownership"
	BlockerGlobalRequirement        BlockerKind = "global-requirement"
	BlockerAlias                    BlockerKind = "alias"
	BlockerSharing                  BlockerKind = "sharing"
	BlockerCompatibility            BlockerKind = "compatibility"
	BlockerHostDiscovery            BlockerKind = "host-discovery"
	BlockerResourceConflict         BlockerKind = "resource-conflict"
	BlockerSelectionUnavailable     BlockerKind = "selection-unavailable"
	BlockerTargetCollision          BlockerKind = "target-collision"
)
