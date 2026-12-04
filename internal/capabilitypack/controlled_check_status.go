package capabilitypack

type ControlledCheckState string

type ControlledCheckStatus struct {
	State            ControlledCheckState `json:"state"`
	Result           ReadinessValue       `json:"result,omitempty"`
	ObservedAt       string               `json:"observed_at,omitempty"`
	ValidityIdentity string               `json:"validity_identity"`
}

const (
	ControlledCheckUnknown ControlledCheckState = "unknown"
	ControlledCheckCurrent ControlledCheckState = "current"
	ControlledCheckStale   ControlledCheckState = "stale"
)
