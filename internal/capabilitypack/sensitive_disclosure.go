package capabilitypack

// ProjectActivationCategory separates consent for each class of sensitive
// project runtime behavior. Its values are portable lock identities.
type ProjectActivationCategory string

// ProjectSensitiveDisclosure is carried in the portable lock. Detail is a
// declared identity, never an observed credential, command argument, or host
// path.
type ProjectSensitiveDisclosure struct {
	Category ProjectActivationCategory `json:"category"`
	Surface  Surface                   `json:"surface"`
	Resource ResourceIdentity          `json:"resource"`
	Detail   string                    `json:"detail"`
}

const (
	ProjectActivationExternalRequirements ProjectActivationCategory = "external-requirements"
	ProjectActivationTrust                ProjectActivationCategory = "trust"
	ProjectActivationAuthentication       ProjectActivationCategory = "authentication"
)
