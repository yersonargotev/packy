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
	Readiness   capabilitypack.ReadinessStatus
	Conditions  []capabilitypack.ReadinessCondition
	// Projections counts the projections the verifying Preview found.
	Projections int
}

// Preview plans the installation of request.
func Preview(ctx context.Context, deps Deps, request InstallRequest) (capabilitypack.ProjectInstallPlan, error) {
	return capabilitypack.PreviewProjectInstall(ctx, deps.core(), capabilitypack.ProjectInstallRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, PackyHome: deps.PackyHome,
		Selection: request.Selection, Aliases: request.Aliases,
	}, deps.Adapters[request.Surface])
}

// PreviewUpdate plans the update of request.
func PreviewUpdate(ctx context.Context, deps Deps, request UpdateRequest) (capabilitypack.ProjectInstallPlan, error) {
	return capabilitypack.PreviewProjectUpdate(ctx, deps.core(), capabilitypack.ProjectUpdateRequest{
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

// Recover rolls back the interrupted project Apply of the project at
// projectRoot from its undo journal, and names it. It is zero when no Apply
// was pending.
func Recover(ctx context.Context, deps Deps, projectRoot string) (capabilitypack.ProjectRecovery, error) {
	return capabilitypack.RecoverProjectApply(ctx, capabilitypack.ProjectRecoveryRequest{
		ProjectRoot: projectRoot, PackyHome: deps.PackyHome, Adapter: capabilitypack.NewProjectSurfaceAdapterSet(deps.Adapters), Contract: deps.Contract,
	})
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

// SurfaceUninstall is the uninstall of one Pack surface from a project
// together with the personal deactivation of that surface it requires.
type SurfaceUninstall struct {
	Pack capabilitypack.ProjectManifestPack
	// Disposition is the disposition of Uninstall, or blocked when
	// Deactivation is blocked.
	Disposition  capabilitypack.ProjectInstallDisposition
	Uninstall    capabilitypack.ProjectUninstallPlan
	Deactivation capabilitypack.ProjectDeactivationPlan
	// Effects are the project files Uninstall changes or removes, and Retained
	// the targets of the projections it keeps.
	Effects  []capabilitypack.ProjectUninstallEffect
	Retained []string
}

// DeactivationPendingError reports a verified uninstall whose personal
// deactivation on Surface did not finish.
type DeactivationPendingError struct {
	Surface capabilitypack.Surface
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
	installation, err := capabilitypack.LoadProjectInstallation(deps.Contract, request.ProjectRoot)
	if err != nil {
		return plan, err
	}
	index := slices.IndexFunc(installation.Manifest.Packs, func(pack capabilitypack.ProjectManifestPack) bool { return pack.ID == request.PackID })
	if index < 0 {
		return plan, fmt.Errorf("capability pack %q is not declared by this project installation", request.PackID)
	}
	plan.Pack = installation.Manifest.Packs[index]
	plan.Deactivation, err = capabilitypack.PreviewProjectDeactivation(ctx, capabilitypack.ProjectDeactivationRequest{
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
	if plan.Deactivation.Disposition == capabilitypack.ProjectDeactivationBlocked {
		plan.Disposition = capabilitypack.ProjectInstallBlocked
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
	if plan.Disposition != capabilitypack.ProjectInstallPreviewable {
		return Result{}, capabilitypack.ProjectUninstallNotActionableError{Disposition: plan.Disposition}
	}
	deactivate := plan.Deactivation.Disposition != capabilitypack.ProjectDeactivationConverged
	if deactivate && (consent.deactivation == "" || consent.deactivation != plan.Deactivation.Digest) {
		return Result{}, errors.New("project deactivation requires approval of the exact destructive-cleanup phase")
	}
	result, err := ApplyUninstall(ctx, deps, plan.Uninstall, consent)
	if err != nil || !deactivate {
		return result, err
	}
	if err := capabilitypack.ApplyProjectDeactivationAfterUninstall(ctx, deps.Contract, plan.Deactivation); err != nil {
		return result, DeactivationPendingError{Surface: plan.Deactivation.Surface, Err: err}
	}
	return result, nil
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
	fresh, err := capabilitypack.RepreviewProjectInstall(ctx, deps.core(), plan, adapter)
	if err != nil {
		return capabilitypack.ProjectInstallPlan{}, err
	}
	if fresh.Observation != plan.Observation {
		return capabilitypack.ProjectInstallPlan{}, capabilitypack.StalePlanError{Precondition: "project targets changed after preview"}
	}
	return fresh, nil
}

func verify(ctx context.Context, deps Deps, plan capabilitypack.ProjectInstallPlan, adapter capabilitypack.SurfaceAdapter) (capabilitypack.ProjectInstallPlan, error) {
	verified, err := capabilitypack.RepreviewProjectInstall(ctx, deps.core(), plan, adapter)
	if err == nil && verified.Disposition != capabilitypack.ProjectInstallConverged {
		err = fmt.Errorf("%w: disposition=%s blockers=%v", capabilitypack.ErrVerificationFailed, verified.Disposition, verified.Blockers)
	}
	return verified, err
}

func (d Deps) core() capabilitypack.Deps {
	return capabilitypack.Deps{Catalog: d.Catalog, Contract: d.Contract, Tools: d.Tools, Clock: d.Clock}
}

func (d Deps) observedAt() time.Time { return d.Clock().UTC().Truncate(time.Second) }
