package capabilitypack

import "context"

type ProjectRecoveryRequest struct {
	ProjectRoot string
	PackyHome   string
	Adapter     SurfaceAdapter
}

// ProjectRecovery names the interrupted Apply a recovery finished. It is zero
// when no Apply was pending.
type ProjectRecovery struct {
	Operation string
	PackID    string
	Committed bool
}

// RecoverProjectApply restores an interrupted project Apply. Project Apply
// keeps no journal yet, so there is nothing to recover.
func RecoverProjectApply(context.Context, ProjectRecoveryRequest) (ProjectRecovery, error) {
	return ProjectRecovery{}, nil
}
