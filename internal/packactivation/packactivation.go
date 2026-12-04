// Package packactivation activates, updates, and deactivates a Pack on one
// CLI surface of the workstation. Preview computes the sealed plan, Approve
// records the consent of a person to its approval-required phases, and Apply
// runs the approved plan against the surface and the installed Pack receipts
// of Packy Home and verifies that the surface converged.
package packactivation

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
)

// Deps are what global Pack activation reads and writes.
type Deps struct {
	Catalog pack.Catalog
	// Receipts stores the installed Pack receipts of Packy Home.
	Receipts lifecycle.ActivationStore
	// Adapters project the catalog onto the workstation, one per surface.
	Adapters  map[pack.Surface]lifecycle.SurfaceAdapter
	Tools     lifecycle.ExecutableResolver
	Acquirers map[pack.SurfaceCapabilityType]lifecycle.ExecutableAcquirer
	Executor  lifecycle.ExternalExecutor
	Clock     func() time.Time
}

// Consent approves the approval-required phases of one exact plan.
type Consent struct {
	approvals []lifecycle.Consent
}

// Preview plans the activation of request.
func Preview(ctx context.Context, deps Deps, request lifecycle.ActivationRequest) (lifecycle.ReconciliationPlan, error) {
	return lifecycle.Preview(ctx, deps.core(), request)
}

// PreviewUpdate plans the update of request to the catalog-current version.
func PreviewUpdate(ctx context.Context, deps Deps, request lifecycle.UpdateRequest) (lifecycle.ReconciliationPlan, error) {
	return lifecycle.PreviewUpdate(ctx, deps.core(), request)
}

// PreviewDeactivate plans the deactivation of request.
func PreviewDeactivate(ctx context.Context, deps Deps, request lifecycle.DeactivationRequest) (lifecycle.ReconciliationPlan, error) {
	return lifecycle.PreviewDeactivate(ctx, deps.core(), request)
}

// Approve records consent to plan when approved names exactly its
// approval-required phases, in plan order.
func Approve(plan lifecycle.ReconciliationPlan, approved []lifecycle.ConsentKind) (Consent, error) {
	required := []lifecycle.ConsentKind{}
	consent := Consent{}
	for _, phase := range plan.Phases() {
		if phase.ApprovalRequired {
			required = append(required, phase.Kind)
			consent.approvals = append(consent.approvals, plan.Approve(phase.Kind))
		}
	}
	if !slices.Equal(approved, required) {
		return Consent{}, fmt.Errorf("approved effect classes %v do not match required classes %v", approved, required)
	}
	return consent, nil
}

// Apply runs plan with consent and verifies the surface converged.
func Apply(ctx context.Context, deps Deps, plan lifecycle.ReconciliationPlan, consent Consent) (lifecycle.ApplyResult, error) {
	return lifecycle.Apply(ctx, deps.core(), lifecycle.ApplyRequest{Plan: plan, Approvals: consent.approvals})
}

func (d Deps) core() lifecycle.Deps {
	return lifecycle.Deps{Catalog: d.Catalog, Receipts: d.Receipts, Adapters: d.Adapters, Tools: d.Tools, Acquirers: d.Acquirers, Executor: d.Executor, Clock: d.Clock}
}
