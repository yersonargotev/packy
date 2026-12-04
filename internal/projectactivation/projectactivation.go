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

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what personal project activation reads and writes.
type Deps struct {
	// Catalog resolves installed Packs for readiness evidence and global
	// composition. It is empty when only RegisteredCatalogs are known.
	Catalog capabilitypack.Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so receipts are inspected without any Catalog Snapshot.
	RegisteredCatalogs []string
	Contract           projectcontract.Store
	// Receipts are the installed Pack receipts of Packy Home. Nil skips
	// composing the project runtime with global activations.
	Receipts  capabilitypack.ActivationStore
	Tools     capabilitypack.ExecutableResolver
	Clock     func() time.Time
	PackyHome string
	// Adapters observe the personal runtime of each surface.
	Adapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
}

// Request names the Pack surface of the project at ProjectRoot.
type Request struct {
	PackID      string
	Surface     capabilitypack.Surface
	ProjectRoot string
}

// Consent approves one exact plan.
type Consent struct {
	digest    string
	approvals []capabilitypack.ProjectActivationApproval
}

// Preview plans the personal activation of request.
func Preview(ctx context.Context, deps Deps, request Request) (capabilitypack.JSONProjectActivationPreview, error) {
	return deps.engine().PreviewProjectActivation(ctx, capabilitypack.ProjectActivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome, Adapter: deps.Adapters[request.Surface],
	})
}

// Approve records consent to plan when approved names exactly its disclosed
// categories, in plan order.
func Approve(plan capabilitypack.JSONProjectActivationPreview, approved []capabilitypack.ProjectActivationCategory) (Consent, error) {
	disclosed := make([]capabilitypack.ProjectActivationCategory, 0, len(plan.Categories))
	consent := Consent{digest: plan.Digest, approvals: make([]capabilitypack.ProjectActivationApproval, 0, len(plan.Categories))}
	for _, category := range plan.Categories {
		disclosed = append(disclosed, category.Kind)
		consent.approvals = append(consent.approvals, capabilitypack.ProjectActivationApproval{Category: category.Kind, Digest: plan.Digest})
	}
	if !slices.Equal(approved, disclosed) {
		return Consent{}, fmt.Errorf("approved categories %v do not match disclosed categories %v", approved, disclosed)
	}
	return consent, nil
}

// Apply records the personal activation plan describes, with consent.
func Apply(ctx context.Context, deps Deps, plan capabilitypack.JSONProjectActivationPreview, consent Consent) (capabilitypack.ProjectActivationApplyResult, error) {
	return deps.engine().ApplyProjectActivation(ctx, capabilitypack.ProjectActivationApplyRequest{Preview: plan, Approvals: consent.approvals, Adapter: deps.Adapters[plan.Surface]})
}

// PreviewDeactivate plans the personal deactivation of request.
func PreviewDeactivate(ctx context.Context, deps Deps, request Request) (capabilitypack.JSONProjectDeactivationPreview, error) {
	return capabilitypack.PreviewProjectDeactivation(ctx, capabilitypack.ProjectDeactivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: deps.Contract, PackyHome: deps.PackyHome,
	})
}

// ApproveDeactivate records consent to the destructive cleanup of exactly
// plan.
func ApproveDeactivate(plan capabilitypack.JSONProjectDeactivationPreview) Consent {
	return Consent{digest: plan.Digest}
}

// ApplyDeactivate removes the personal activation plan describes, with
// consent.
func ApplyDeactivate(ctx context.Context, deps Deps, plan capabilitypack.JSONProjectDeactivationPreview, consent Consent) (capabilitypack.ProjectDeactivationApplyResult, error) {
	return capabilitypack.ApplyProjectDeactivation(ctx, capabilitypack.ProjectDeactivationApplyRequest{Preview: plan, DestructiveCleanupApproved: consent.approves(plan)})
}

// ApplyDeactivateAfterUninstall removes the personal activation plan
// describes once a project uninstall has removed the Pack, provided the
// consented personal effects did not change.
func ApplyDeactivateAfterUninstall(ctx context.Context, deps Deps, plan capabilitypack.JSONProjectDeactivationPreview, consent Consent) (capabilitypack.ProjectDeactivationApplyResult, error) {
	if !consent.approves(plan) {
		return capabilitypack.ProjectDeactivationApplyResult{}, errors.New("project deactivation requires approval of the exact destructive-cleanup phase")
	}
	return capabilitypack.ApplyProjectDeactivationAfterUninstall(ctx, plan)
}

func (c Consent) approves(plan capabilitypack.JSONProjectDeactivationPreview) bool {
	return c.digest != "" && c.digest == plan.Digest
}

func (d Deps) engine() capabilitypack.Facade {
	options := []capabilitypack.FacadeOption{
		capabilitypack.WithClock(d.Clock),
		capabilitypack.WithProjectContract(d.Contract),
		capabilitypack.WithExternalEffects(d.Tools, nil, nil),
	}
	if d.RegisteredCatalogs != nil {
		options = append(options, capabilitypack.WithRegisteredCatalogs(d.RegisteredCatalogs))
	}
	if d.Receipts != nil {
		options = append(options, capabilitypack.WithActivation(d.Receipts, nil))
	}
	return capabilitypack.NewFacade(d.Catalog, options...)
}
