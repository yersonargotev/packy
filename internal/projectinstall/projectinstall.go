// Package projectinstall installs, updates, and uninstalls a Pack in a
// project. Preview computes the plan, Approve records the consent of a person,
// and Apply runs the plan behind three safety steps: confirm the project is
// unchanged since Preview, write it under the undo journal, and verify the
// result.
package projectinstall

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what project installation reads and writes.
type Deps struct {
	// Catalog is the catalog to install from; uninstall does not read it.
	Catalog   capabilitypack.Catalog
	Contract  projectcontract.Store
	Tools     capabilitypack.ExecutableResolver
	Clock     func() time.Time
	PackyHome string
	// Adapters project the catalog into a project, one per surface.
	Adapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
}

// InstallRequest installs Pack PackID on one surface of the project at
// ProjectRoot.
type InstallRequest struct {
	PackID      string
	Surface     capabilitypack.Surface
	ProjectRoot string
	Selection   capabilitypack.ResourceSelection
	Aliases     []capabilitypack.SurfaceAlias
}

// UpdateRequest updates one installed project Pack surface to the current
// catalog version.
type UpdateRequest struct {
	PackID      string
	Surface     capabilitypack.Surface
	ProjectRoot string
	// Selection replaces the installed resource selection; nil keeps it.
	Selection *capabilitypack.ResourceSelection
	Force     bool
}

// UninstallRequest removes Pack PackID from the project at ProjectRoot, from
// one Surface or, when Surface is empty, from every surface.
type UninstallRequest struct {
	PackID      string
	Surface     capabilitypack.Surface
	ProjectRoot string
	// Force removes drifted projections that the lock proves the Pack owns.
	Force bool
}

// Consent approves one exact plan. Retirements of a project update also need
// approval of the destructive cleanup.
type Consent struct {
	observation        string
	destructiveCleanup bool
}

// Status is how an Apply ended.
type Status string

const (
	// Verified means Apply wrote the plan and verified the project converged.
	Verified Status = "verified"
	// NoOp means the project already matched the plan.
	NoOp Status = "no-op"
)

// Result is the verified outcome of an Apply.
type Result struct {
	Status      Status
	Observation string
	Readiness   capabilitypack.ReadinessStatus
	Conditions  []capabilitypack.ReadinessCondition
	// Projections counts the projections the verifying Preview found.
	Projections int
}

// Preview plans the installation of request.
func Preview(ctx context.Context, deps Deps, request InstallRequest) (capabilitypack.ProjectInstallPlan, error) {
	return deps.planner().PreviewProjectInstall(ctx, capabilitypack.ProjectInstallRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome,
		Selection: request.Selection, Aliases: request.Aliases,
	}, deps.Adapters[request.Surface])
}

// PreviewUpdate plans the update of request.
func PreviewUpdate(ctx context.Context, deps Deps, request UpdateRequest) (capabilitypack.ProjectInstallPlan, error) {
	return deps.planner().PreviewProjectUpdate(ctx, capabilitypack.ProjectUpdateRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome,
		Selection: request.Selection, Force: request.Force,
	}, deps.Adapters[request.Surface])
}

// Approve records consent to Apply exactly plan, and to its destructive
// cleanup when destructiveCleanup is set.
func Approve(plan capabilitypack.ProjectInstallPlan, destructiveCleanup bool) Consent {
	return Consent{observation: plan.Observation, destructiveCleanup: destructiveCleanup}
}

// Apply installs or updates the project as plan describes, with consent.
func Apply(ctx context.Context, deps Deps, plan capabilitypack.ProjectInstallPlan, consent Consent) (Result, error) {
	if consent.observation != plan.Observation {
		return Result{}, errors.New("project installation consent approves a different preview")
	}
	if plan.Disposition == capabilitypack.ProjectInstallBlocked {
		return Result{}, capabilitypack.ProjectInstallNotActionableError{Disposition: plan.Disposition}
	}
	if len(plan.Retirements) > 0 && !consent.destructiveCleanup {
		return Result{}, errors.New("project update retirement requires approval of the exact destructive-cleanup phase")
	}
	adapter := deps.Adapters[plan.Surface]
	apply, err := capabilitypack.BeginProjectApply(ctx, deps.PackyHome, plan, adapter)
	if err != nil {
		return Result{}, err
	}
	defer apply.Close()
	fresh, err := confirmUnchanged(ctx, deps, plan, adapter)
	if err != nil {
		return Result{}, err
	}
	if fresh.Disposition == capabilitypack.ProjectInstallConverged {
		return Result{Status: NoOp, Observation: fresh.Observation, Readiness: fresh.ExpectedReadiness, Conditions: fresh.Conditions}, nil
	}
	if fresh.Disposition != capabilitypack.ProjectInstallPreviewable {
		return Result{}, capabilitypack.ProjectInstallNotActionableError{Disposition: fresh.Disposition}
	}
	if err := apply.WriteInstall(ctx, deps.Contract, fresh, deps.observedAt()); err != nil {
		return Result{}, err
	}
	verified, err := verify(ctx, deps, plan, adapter)
	if err != nil {
		return Result{}, apply.Restore(ctx, err)
	}
	if err := apply.Commit(); err != nil {
		return Result{}, err
	}
	return Result{Status: Verified, Observation: verified.Observation, Readiness: verified.ExpectedReadiness, Conditions: verified.Conditions, Projections: len(verified.Projections)}, nil
}

// PreviewUninstall plans the uninstall of request.
func PreviewUninstall(ctx context.Context, deps Deps, request UninstallRequest) (capabilitypack.ProjectUninstallPlan, error) {
	return capabilitypack.PreviewProjectUninstall(ctx, capabilitypack.ProjectUninstallRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: deps.Contract,
		Force: request.Force, ObservedAt: deps.Clock(),
	}, deps.Adapters)
}

// ApproveUninstall records consent to uninstall exactly plan.
func ApproveUninstall(plan capabilitypack.ProjectUninstallPlan) Consent {
	return Consent{observation: plan.Observation}
}

// ApplyUninstall removes from the project what plan describes, with consent.
func ApplyUninstall(ctx context.Context, deps Deps, plan capabilitypack.ProjectUninstallPlan, consent Consent) (Result, error) {
	if consent.observation != plan.Observation {
		return Result{}, errors.New("project uninstall consent approves a different preview")
	}
	if plan.Disposition != capabilitypack.ProjectInstallPreviewable {
		return Result{}, capabilitypack.ProjectUninstallNotActionableError{Disposition: plan.Disposition}
	}
	apply, err := capabilitypack.BeginProjectUninstall(ctx, deps.PackyHome, plan, deps.Adapters)
	if err != nil {
		return Result{}, err
	}
	defer apply.Close()
	fresh, err := confirmUninstallUnchanged(ctx, deps, plan)
	if err != nil {
		return Result{}, err
	}
	if err := apply.WriteUninstall(ctx, deps.Contract, fresh); err != nil {
		return Result{}, err
	}
	if err := capabilitypack.VerifyProjectUninstall(deps.Contract, fresh); err != nil {
		return Result{}, apply.Restore(ctx, err)
	}
	if err := apply.Commit(); err != nil {
		return Result{}, err
	}
	fresh.RemoveEmptyParents()
	return Result{Status: Verified, Observation: fresh.Observation, Projections: len(fresh.Projections)}, nil
}

func confirmUninstallUnchanged(ctx context.Context, deps Deps, plan capabilitypack.ProjectUninstallPlan) (capabilitypack.ProjectUninstallPlan, error) {
	fresh, err := capabilitypack.RepreviewProjectUninstall(ctx, plan, deps.Adapters)
	if err != nil {
		return capabilitypack.ProjectUninstallPlan{}, err
	}
	if fresh.Observation != plan.Observation {
		return capabilitypack.ProjectUninstallPlan{}, capabilitypack.StalePlanError{Precondition: "project targets changed after preview"}
	}
	if fresh.Disposition != capabilitypack.ProjectInstallPreviewable {
		return capabilitypack.ProjectUninstallPlan{}, capabilitypack.ProjectUninstallNotActionableError{Disposition: fresh.Disposition}
	}
	return fresh, nil
}

func confirmUnchanged(ctx context.Context, deps Deps, plan capabilitypack.ProjectInstallPlan, adapter capabilitypack.SurfaceAdapter) (capabilitypack.ProjectInstallPlan, error) {
	fresh, err := deps.planner().RepreviewProjectInstall(ctx, plan, adapter)
	if err != nil {
		return capabilitypack.ProjectInstallPlan{}, err
	}
	if fresh.Observation != plan.Observation {
		return capabilitypack.ProjectInstallPlan{}, capabilitypack.StalePlanError{Precondition: "project targets changed after preview"}
	}
	return fresh, nil
}

func verify(ctx context.Context, deps Deps, plan capabilitypack.ProjectInstallPlan, adapter capabilitypack.SurfaceAdapter) (capabilitypack.ProjectInstallPlan, error) {
	verified, err := deps.planner().RepreviewProjectInstall(ctx, plan, adapter)
	if err == nil && verified.Disposition != capabilitypack.ProjectInstallConverged {
		err = fmt.Errorf("%w: disposition=%s blockers=%v", capabilitypack.ErrVerificationFailed, verified.Disposition, verified.Blockers)
	}
	return verified, err
}

func (d Deps) planner() capabilitypack.Facade {
	return capabilitypack.NewFacade(d.Catalog,
		capabilitypack.WithClock(d.Clock),
		capabilitypack.WithProjectContract(d.Contract),
		capabilitypack.WithExternalEffects(d.Tools, nil, nil),
	)
}

func (d Deps) observedAt() time.Time { return d.Clock().UTC().Truncate(time.Second) }
