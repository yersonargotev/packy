// Package projectactivation activates and deactivates the personal runtime
// effects of a Pack installed in a project. Preview computes the sealed plan,
// Approve records the consent of a person to every disclosed category, and
// Apply confirms the plan is unchanged and records the activation in Packy
// Home. Deactivation removes that record after consent to the destructive
// cleanup.
package projectactivation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

// Deps are what personal project activation reads and writes.
type Deps struct {
	// Catalog resolves installed Packs for readiness evidence and global
	// composition. It is empty when only RegisteredCatalogs are known.
	Catalog pack.Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so receipts are inspected without any Catalog Snapshot.
	RegisteredCatalogs []string
	Contract           projectcontract.Store
	// Receipts are the installed Pack receipts of Packy Home. Nil skips
	// composing the project runtime with global activations.
	Receipts  lifecycle.ActivationStore
	Tools     lifecycle.ExecutableResolver
	Clock     func() time.Time
	PackyHome string
	// Adapters observe the personal runtime of each surface.
	Adapters map[pack.Surface]lifecycle.SurfaceAdapter
}

// Request names the Pack surface of the project at ProjectRoot.
type Request struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
}

// Consent approves one exact plan.
type Consent struct {
	digest    string
	approvals []lifecycle.ProjectActivationApproval
}

// Preview plans the personal activation of request.
func Preview(ctx context.Context, deps Deps, request Request) (lifecycle.ProjectActivationPlan, error) {
	return lifecycle.PreviewProjectActivation(ctx, deps.core(), lifecycle.ProjectActivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome, Adapter: deps.Adapters[request.Surface],
	})
}

// Approve records consent to plan when approved names exactly its disclosed
// categories, in plan order.
func Approve(plan lifecycle.ProjectActivationPlan, approved []receipt.ProjectActivationCategory) (Consent, error) {
	disclosed := make([]receipt.ProjectActivationCategory, 0, len(plan.Categories))
	consent := Consent{digest: plan.Digest, approvals: make([]lifecycle.ProjectActivationApproval, 0, len(plan.Categories))}
	for _, category := range plan.Categories {
		disclosed = append(disclosed, category.Kind)
		consent.approvals = append(consent.approvals, lifecycle.ProjectActivationApproval{Category: category.Kind, Digest: plan.Digest})
	}
	if !slices.Equal(approved, disclosed) {
		return Consent{}, fmt.Errorf("approved categories %v do not match disclosed categories %v", approved, disclosed)
	}
	return consent, nil
}

// Apply records the personal activation plan describes, with consent.
func Apply(ctx context.Context, deps Deps, plan lifecycle.ProjectActivationPlan, consent Consent) (lifecycle.ProjectActivationResult, error) {
	return lifecycle.ApplyProjectActivation(ctx, deps.core(), lifecycle.ProjectActivationApplyRequest{Plan: plan, Approvals: consent.approvals, Adapter: deps.Adapters[plan.Surface]})
}

// PreviewDeactivate plans the personal deactivation of request.
func PreviewDeactivate(ctx context.Context, deps Deps, request Request) (lifecycle.ProjectDeactivationPlan, error) {
	return lifecycle.PreviewProjectDeactivation(ctx, lifecycle.ProjectDeactivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: deps.Contract, PackyHome: deps.PackyHome,
	})
}

// ApproveDeactivate records consent to the destructive cleanup of exactly
// plan.
func ApproveDeactivate(plan lifecycle.ProjectDeactivationPlan) Consent {
	return Consent{digest: plan.Digest}
}

// ApplyDeactivate removes the personal activation plan describes, with
// consent.
func ApplyDeactivate(ctx context.Context, deps Deps, plan lifecycle.ProjectDeactivationPlan, consent Consent) error {
	return lifecycle.ApplyProjectDeactivation(ctx, lifecycle.ProjectDeactivationApplyRequest{Plan: plan, Contract: deps.Contract, DestructiveCleanupApproved: consent.approves(plan)})
}

// ApplyDeactivateAfterUninstall removes the personal activation plan
// describes once a project uninstall has removed the Pack, provided the
// consented personal effects did not change.
func ApplyDeactivateAfterUninstall(ctx context.Context, deps Deps, plan lifecycle.ProjectDeactivationPlan, consent Consent) error {
	if !consent.approves(plan) {
		return errors.New("project deactivation requires approval of the exact destructive-cleanup phase")
	}
	return lifecycle.ApplyProjectDeactivationAfterUninstall(ctx, deps.Contract, plan)
}

func (c Consent) approves(plan lifecycle.ProjectDeactivationPlan) bool {
	return c.digest != "" && c.digest == plan.Digest
}

func (d Deps) core() lifecycle.Deps {
	return lifecycle.Deps{Catalog: d.Catalog, RegisteredCatalogs: d.RegisteredCatalogs, Contract: d.Contract, Receipts: d.Receipts, Tools: d.Tools, Clock: d.Clock}
}
