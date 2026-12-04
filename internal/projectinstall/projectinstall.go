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
	"slices"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

// Deps are what project installation reads and writes.
type Deps struct {
	// Catalog is the catalog to install from; uninstall does not read it.
	Catalog   pack.Catalog
	Contract  projectcontract.Store
	Tools     lifecycle.ExecutableResolver
	Clock     func() time.Time
	PackyHome string
	// Adapters project the catalog into a project, one per surface.
	Adapters map[pack.Surface]lifecycle.SurfaceAdapter
}

// InstallRequest installs Pack PackID on one surface of the project at
// ProjectRoot.
type InstallRequest struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
	Selection   pack.ResourceSelection
	Aliases     []receipt.SurfaceAlias
}

// UpdateRequest updates one installed project Pack surface to the current
// catalog version.
type UpdateRequest struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
	// Selection replaces the installed resource selection; nil keeps it.
	Selection *pack.ResourceSelection
	Force     bool
}

// UninstallRequest removes Pack PackID from the project at ProjectRoot, from
// one Surface or, when Surface is empty, from every surface.
type UninstallRequest struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
	// Force removes drifted projections that the lock proves the Pack owns.
	Force bool
}

// Consent approves one exact plan. Retirements of a project update also need
// approval of the destructive cleanup, and a surface uninstall approves the
// exact personal deactivation it requires.
type Consent struct {
	observation        string
	destructiveCleanup bool
	deactivation       string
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
	Readiness   readiness.ReadinessStatus
	Conditions  []readiness.ReadinessCondition
	// Projections counts the projections the verifying Preview found.
	Projections int
}

// Preview plans the installation of request.
func Preview(ctx context.Context, deps Deps, request InstallRequest) (lifecycle.ProjectInstallPlan, error) {
	return lifecycle.PreviewProjectInstall(ctx, deps.core(), lifecycle.ProjectInstallRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome,
		Selection: request.Selection, Aliases: request.Aliases,
	}, deps.Adapters[request.Surface])
}

// PreviewUpdate plans the update of request.
func PreviewUpdate(ctx context.Context, deps Deps, request UpdateRequest) (lifecycle.ProjectInstallPlan, error) {
	return lifecycle.PreviewProjectUpdate(ctx, deps.core(), lifecycle.ProjectUpdateRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome,
		Selection: request.Selection, Force: request.Force,
	}, deps.Adapters[request.Surface])
}

// Approve records consent to Apply exactly plan, and to its destructive
// cleanup when destructiveCleanup is set.
func Approve(plan lifecycle.ProjectInstallPlan, destructiveCleanup bool) Consent {
	return Consent{observation: plan.Observation, destructiveCleanup: destructiveCleanup}
}

// Apply installs or updates the project as plan describes, with consent.
func Apply(ctx context.Context, deps Deps, plan lifecycle.ProjectInstallPlan, consent Consent) (Result, error) {
	if consent.observation != plan.Observation {
		return Result{}, errors.New("project installation consent approves a different preview")
	}
	if plan.Disposition == lifecycle.ProjectInstallBlocked {
		return Result{}, lifecycle.ProjectInstallNotActionableError{Disposition: plan.Disposition}
	}
	if len(plan.Retirements) > 0 && !consent.destructiveCleanup {
		return Result{}, errors.New("project update retirement requires approval of the exact destructive-cleanup phase")
	}
	adapter := deps.Adapters[plan.Surface]
	apply, err := lifecycle.BeginProjectApply(ctx, deps.PackyHome, plan, adapter)
	if err != nil {
		return Result{}, err
	}
	defer apply.Close()
	fresh, err := confirmUnchanged(ctx, deps, plan, adapter)
	if err != nil {
		return Result{}, err
	}
	if fresh.Disposition == lifecycle.ProjectInstallConverged {
		return Result{Status: NoOp, Observation: fresh.Observation, Readiness: fresh.ExpectedReadiness, Conditions: fresh.Conditions}, nil
	}
	if fresh.Disposition != lifecycle.ProjectInstallPreviewable {
		return Result{}, lifecycle.ProjectInstallNotActionableError{Disposition: fresh.Disposition}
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

// Recover rolls back the interrupted project Apply of the project at
// projectRoot from its undo journal, and names it. It is zero when no Apply
// was pending.
func Recover(ctx context.Context, deps Deps, projectRoot string) (lifecycle.ProjectRecovery, error) {
	return lifecycle.RecoverProjectApply(ctx, lifecycle.ProjectRecoveryRequest{
		ProjectRoot: projectRoot, PackyHome: deps.PackyHome, Adapter: lifecycle.NewProjectSurfaceAdapterSet(deps.Adapters), Contract: deps.Contract,
	})
}

// PreviewUninstall plans the uninstall of request.
func PreviewUninstall(ctx context.Context, deps Deps, request UninstallRequest) (lifecycle.ProjectUninstallPlan, error) {
	return lifecycle.PreviewProjectUninstall(ctx, lifecycle.ProjectUninstallRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: deps.Contract,
		Force: request.Force, ObservedAt: deps.Clock(),
	}, deps.Adapters)
}

// ApproveUninstall records consent to uninstall exactly plan.
func ApproveUninstall(plan lifecycle.ProjectUninstallPlan) Consent {
	return Consent{observation: plan.Observation}
}

// ApplyUninstall removes from the project what plan describes, with consent.
func ApplyUninstall(ctx context.Context, deps Deps, plan lifecycle.ProjectUninstallPlan, consent Consent) (Result, error) {
	if consent.observation != plan.Observation {
		return Result{}, errors.New("project uninstall consent approves a different preview")
	}
	if plan.Disposition != lifecycle.ProjectInstallPreviewable {
		return Result{}, lifecycle.ProjectUninstallNotActionableError{Disposition: plan.Disposition}
	}
	apply, err := lifecycle.BeginProjectUninstall(ctx, deps.PackyHome, plan, deps.Adapters)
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
	if err := lifecycle.VerifyProjectUninstall(deps.Contract, fresh); err != nil {
		return Result{}, apply.Restore(ctx, err)
	}
	if err := apply.Commit(); err != nil {
		return Result{}, err
	}
	fresh.RemoveEmptyParents()
	return Result{Status: Verified, Observation: fresh.Observation, Projections: len(fresh.Projections)}, nil
}

// SurfaceUninstall is the uninstall of one Pack surface from a project
// together with the personal deactivation of that surface it requires.
type SurfaceUninstall struct {
	Pack lifecycle.ProjectManifestPack
	// Disposition is the disposition of Uninstall, or blocked when
	// Deactivation is blocked.
	Disposition  lifecycle.ProjectInstallDisposition
	Uninstall    lifecycle.ProjectUninstallPlan
	Deactivation lifecycle.ProjectDeactivationPlan
	// Effects are the project files Uninstall changes or removes, and Retained
	// the targets of the projections it keeps.
	Effects  []lifecycle.ProjectUninstallEffect
	Retained []string
}

// DeactivationPendingError reports a verified uninstall whose personal
// deactivation on Surface did not finish.
type DeactivationPendingError struct {
	Surface pack.Surface
	Err     error
}

func (e DeactivationPendingError) Error() string { return e.Err.Error() }
func (e DeactivationPendingError) Unwrap() error { return e.Err }

// PreviewSurfaceUninstall plans the uninstall of request.Surface from the
// project and the personal deactivation of that surface.
func PreviewSurfaceUninstall(ctx context.Context, deps Deps, request UninstallRequest) (SurfaceUninstall, error) {
	var plan SurfaceUninstall
	if request.PackID == "" || request.Surface == "" {
		return plan, errors.New("project Pack uninstall preview requires the Pack, surface, project root, contract store, Packy Home, and lifecycle adapters")
	}
	installation, err := lifecycle.LoadProjectInstallation(deps.Contract, request.ProjectRoot)
	if err != nil {
		return plan, err
	}
	index := slices.IndexFunc(installation.Manifest.Packs, func(pack lifecycle.ProjectManifestPack) bool { return pack.ID == request.PackID })
	if index < 0 {
		return plan, fmt.Errorf("capability pack %q is not declared by this project installation", request.PackID)
	}
	plan.Pack = installation.Manifest.Packs[index]
	plan.Deactivation, err = lifecycle.PreviewProjectDeactivation(ctx, lifecycle.ProjectDeactivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: deps.Contract, PackyHome: deps.PackyHome,
	})
	if err != nil {
		return plan, err
	}
	plan.Uninstall, err = PreviewUninstall(ctx, deps, request)
	if err != nil {
		return plan, err
	}
	if plan.Effects, err = plan.Uninstall.Effects(); err != nil {
		return plan, err
	}
	planned := make(map[string]bool, len(plan.Effects))
	for _, effect := range plan.Effects {
		planned[effect.Target] = true
	}
	for _, projection := range plan.Uninstall.Projections {
		if !planned[projection.Target] {
			plan.Retained = append(plan.Retained, projection.Target)
		}
	}
	plan.Disposition = plan.Uninstall.Disposition
	if plan.Deactivation.Disposition == lifecycle.ProjectDeactivationBlocked {
		plan.Disposition = lifecycle.ProjectInstallBlocked
	}
	return plan, nil
}

// ApproveSurfaceUninstall records consent to uninstall exactly plan and to its
// personal deactivation.
func ApproveSurfaceUninstall(plan SurfaceUninstall) Consent {
	return Consent{observation: plan.Uninstall.Observation, deactivation: plan.Deactivation.Digest}
}

// ApplySurfaceUninstall uninstalls what plan describes, with consent, and then
// removes its personal activation. It returns a DeactivationPendingError when
// the uninstall is verified but the personal deactivation did not finish.
func ApplySurfaceUninstall(ctx context.Context, deps Deps, plan SurfaceUninstall, consent Consent) (Result, error) {
	if plan.Disposition != lifecycle.ProjectInstallPreviewable {
		return Result{}, lifecycle.ProjectUninstallNotActionableError{Disposition: plan.Disposition}
	}
	deactivate := plan.Deactivation.Disposition != lifecycle.ProjectDeactivationConverged
	if deactivate && (consent.deactivation == "" || consent.deactivation != plan.Deactivation.Digest) {
		return Result{}, errors.New("project deactivation requires approval of the exact destructive-cleanup phase")
	}
	result, err := ApplyUninstall(ctx, deps, plan.Uninstall, consent)
	if err != nil || !deactivate {
		return result, err
	}
	if err := lifecycle.ApplyProjectDeactivationAfterUninstall(ctx, deps.Contract, plan.Deactivation); err != nil {
		return result, DeactivationPendingError{Surface: plan.Deactivation.Surface, Err: err}
	}
	return result, nil
}

func confirmUninstallUnchanged(ctx context.Context, deps Deps, plan lifecycle.ProjectUninstallPlan) (lifecycle.ProjectUninstallPlan, error) {
	fresh, err := lifecycle.RepreviewProjectUninstall(ctx, plan, deps.Adapters)
	if err != nil {
		return lifecycle.ProjectUninstallPlan{}, err
	}
	if fresh.Observation != plan.Observation {
		return lifecycle.ProjectUninstallPlan{}, receipt.StalePlanError{Precondition: "project targets changed after preview"}
	}
	if fresh.Disposition != lifecycle.ProjectInstallPreviewable {
		return lifecycle.ProjectUninstallPlan{}, lifecycle.ProjectUninstallNotActionableError{Disposition: fresh.Disposition}
	}
	return fresh, nil
}

func confirmUnchanged(ctx context.Context, deps Deps, plan lifecycle.ProjectInstallPlan, adapter lifecycle.SurfaceAdapter) (lifecycle.ProjectInstallPlan, error) {
	fresh, err := lifecycle.RepreviewProjectInstall(ctx, deps.core(), plan, adapter)
	if err != nil {
		return lifecycle.ProjectInstallPlan{}, err
	}
	if fresh.Observation != plan.Observation {
		return lifecycle.ProjectInstallPlan{}, receipt.StalePlanError{Precondition: "project targets changed after preview"}
	}
	return fresh, nil
}

func verify(ctx context.Context, deps Deps, plan lifecycle.ProjectInstallPlan, adapter lifecycle.SurfaceAdapter) (lifecycle.ProjectInstallPlan, error) {
	verified, err := lifecycle.RepreviewProjectInstall(ctx, deps.core(), plan, adapter)
	if err == nil && verified.Disposition != lifecycle.ProjectInstallConverged {
		err = fmt.Errorf("%w: disposition=%s blockers=%v", lifecycle.ErrVerificationFailed, verified.Disposition, verified.Blockers)
	}
	return verified, err
}

func (d Deps) core() lifecycle.Deps {
	return lifecycle.Deps{Catalog: d.Catalog, Contract: d.Contract, Tools: d.Tools, Clock: d.Clock}
}

func (d Deps) observedAt() time.Time { return d.Clock().UTC().Truncate(time.Second) }
