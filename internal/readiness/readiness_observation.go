package readiness

import (
	"fmt"

	"github.com/yersonargotev/packy/internal/pack"
)

// ReadinessObservation is fresh host-owned evidence. Observed distinguishes a
// negative observation from an adapter that cannot inspect that dimension.
type ReadinessObservation struct {
	SkillDiscovery           []SkillDiscoveryFact
	AuthorizationObserved    bool
	Authorized               bool
	UsabilityObserved        bool
	Usable                   bool
	OptionalAuthorities      []OptionalAuthorityObservation
	PendingHumanActions      []string
	ControlledCheckSatisfies []string
	Evidence                 []string
}

type ProjectionHealth string

type ProjectionStatus struct {
	ID, Target, ObservedFingerprint, DesiredFingerprint string
	Health                                              ProjectionHealth
	Owner                                               string
}

// OptionalAuthorityObservation reports invocation-time authority separately
// from the required configured/authorized/usable readiness dimensions.
type OptionalAuthorityObservation struct {
	ModeID    string
	Authority string
	State     OptionalAuthorityState
	Fallback  string
}

type OptionalAuthorityState string

// ExecutableResolution is the immutable fact set used to choose an external
// command. It intentionally contains no credentials or tool-owned data.
type ExecutableResolution struct {
	Tool                 string                     `json:"tool"`
	Available            bool                       `json:"available"`
	Path                 string                     `json:"path"`
	ResolvedPath         string                     `json:"resolved_path"`
	Origin               string                     `json:"origin"`
	Version              string                     `json:"version,omitempty"`
	AcquisitionSupported bool                       `json:"acquisition_supported"`
	AcquisitionCommand   string                     `json:"acquisition_command,omitempty"`
	AcquisitionArgs      []string                   `json:"acquisition_args,omitempty"`
	AcquisitionSource    string                     `json:"acquisition_source,omitempty"`
	AcquisitionVersion   string                     `json:"acquisition_version,omitempty"`
	Precondition         string                     `json:"precondition"`
	Capability           pack.SurfaceCapabilityType `json:"-"`
}

// SkillDiscoveryFact compares one intended tree with a same-name tree in a
// native discovery root. It grants no ownership.
type SkillDiscoveryFact struct {
	Host                                                     pack.Surface
	Name, Target, OtherTarget, Fingerprint, OtherFingerprint string
}

func SkillDiscoveryBlockers(facts []SkillDiscoveryFact) []pack.PlanBlocker {
	var blockers []pack.PlanBlocker
	for _, fact := range facts {
		if fact.Fingerprint == fact.OtherFingerprint && fact.Fingerprint != "unverified" {
			continue
		}
		detail := fmt.Sprintf("%s discovers divergent or unverified skill %q at %s and %s; deterministic coexistence is not verified", fact.Host, fact.Name, fact.Target, fact.OtherTarget)
		remediation := fmt.Sprintf("keep only one definition of skill %q in these discovery roots, or use distinct native skill names", fact.Name)
		blockers = append(blockers, pack.PlanBlocker{Kind: pack.BlockerHostDiscovery, Subject: "skill:" + fact.Name, Detail: detail, Remediation: remediation})
	}
	pack.SortBlockers(blockers)
	return blockers
}

const (
	ProjectionVerified  ProjectionHealth = "verified"
	ProjectionMissing   ProjectionHealth = "missing"
	ProjectionDrifted   ProjectionHealth = "drifted"
	ProjectionAmbiguous ProjectionHealth = "ambiguous"
	ProjectionUnmanaged ProjectionHealth = "unmanaged"
)

const (
	OptionalAuthorityAvailable   OptionalAuthorityState = "available"
	OptionalAuthorityUnavailable OptionalAuthorityState = "unavailable"
	OptionalAuthorityUnknown     OptionalAuthorityState = "unknown"
)
