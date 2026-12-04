package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/setuphealth"
	"github.com/yersonargotev/packy/internal/tui"
	"github.com/yersonargotev/packy/internal/workstation"
)

// RunTUI composes the terminal application from Packy's production owners.
func RunTUI(ctx context.Context, a app.App, input io.Reader, output io.Writer) error {
	return tui.Run(ctx, newTUIBackend(a), a.Now, input, output)
}

type tuiBackend struct {
	app app.App
}

func newTUIBackend(a app.App) *tuiBackend {
	return &tuiBackend{app: a}
}

func (b *tuiBackend) Load(ctx context.Context) (tui.Dashboard, error) {
	health, err := diagnoseSetupHealth(ctx, b.app)
	if err != nil {
		return tui.Dashboard{}, fmt.Errorf("diagnose Packy health: %w", err)
	}
	dashboard := tui.Dashboard{
		Health: healthForTUI(health),
		Global: tui.Scope{Available: true},
	}
	snapshot, err := b.app.Workstation().Resolve(workstation.Options{})
	if err != nil {
		return tui.Dashboard{}, fmt.Errorf("resolve workstation context: %w", err)
	}
	sources, err := b.app.Sources(ctx, snapshot)
	if err != nil {
		dashboard.Setup = tui.Setup{
			InitializationAvailable: !b.app.ExplicitCatalogRoot(),
			Blockers: []tui.SetupBlocker{{
				Cause:           fmt.Sprintf("discover reviewed Pack catalog: %v", err),
				AffectedActions: []string{"Pack catalog inspection", "Pack lifecycle actions"},
			}},
		}
		return dashboard, nil
	}
	catalog, err := sources.LoadCatalog(ctx)
	if err != nil {
		dashboard.Setup = tui.Setup{
			InitializationAvailable: !b.app.ExplicitCatalogRoot(),
			Blockers: []tui.SetupBlocker{{
				Cause:           fmt.Sprintf("discover reviewed Pack catalog: %v", err),
				AffectedActions: []string{"Pack catalog inspection", "Pack lifecycle actions"},
			}},
		}
		return dashboard, nil
	}
	details, err := catalog.ListDetails(ctx)
	if err != nil {
		dashboard.Setup = tui.Setup{
			InitializationAvailable: !b.app.ExplicitCatalogRoot(),
			Blockers: []tui.SetupBlocker{{
				Cause:           fmt.Sprintf("load reviewed Pack catalog: %v", err),
				AffectedActions: []string{"Pack catalog inspection", "Pack lifecycle actions"},
			}},
		}
		return dashboard, nil
	}
	if sources.Default {
		dashboard.Catalogs, err = catalogsForTUI(sources)
		if err != nil {
			dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
				Cause:           fmt.Sprintf("inspect registered catalogs: %v", err),
				AffectedActions: []string{"Catalog inspection", "Catalog refresh"},
			})
		}
	}
	currentDetails := append([]capabilitypack.CatalogDetail(nil), details...)
	currentPackIDs := make(map[string]bool, len(details))
	for _, detail := range details {
		currentPackIDs[detail.Pack.ID] = true
	}
	dashboard.Global.Packs = catalogPacksForTUI(details, nil, nil)
	lifecycleFacade, lifecycleErr := b.app.ActivationFacade(ctx)
	if lifecycleErr != nil {
		dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
			Cause:           fmt.Sprintf("compose global Pack status: %v", lifecycleErr),
			AffectedActions: []string{"Global Pack status", "Pack lifecycle actions"},
		})
	} else {
		globalStatus, statusErr := lifecycleFacade.Status(ctx, capabilitypack.StatusRequest{})
		if statusErr != nil {
			dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
				Cause:           fmt.Sprintf("inspect global Pack status: %v", statusErr),
				AffectedActions: []string{"Global Pack status", "Pack lifecycle actions"},
			})
		} else {
			statuses := globalStatusesForTUI(globalStatus)
			withdrawn := make(map[string]bool)
			for packID := range statuses {
				if currentPackIDs[packID] {
					continue
				}
				shown, showErr := lifecycleFacade.Show(ctx, packID)
				if showErr != nil {
					dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
						Cause: fmt.Sprintf("inspect retained Pack %s: %v", packID, showErr), AffectedActions: []string{"Global Pack status", "Pack lifecycle actions"},
					})
					continue
				}
				details = append(details, shown.Detail)
				withdrawn[packID] = true
			}
			dashboard.Global.Packs = catalogPacksForTUI(details, statuses, withdrawn)
		}
	}
	currentDirectory, err := snapshot.CurrentDirectory()
	if err != nil {
		dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
			Cause:           fmt.Sprintf("resolve current directory: %v", err),
			AffectedActions: []string{"Current-project inspection", "Project Pack lifecycle actions"},
		})
		return dashboard, nil
	}
	projectRoot, err := b.app.ProjectContract().Root(currentDirectory)
	if err != nil {
		var absent projectcontract.ProjectNotFoundError
		if errors.As(err, &absent) {
			return dashboard, nil
		}
		dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
			Cause:           fmt.Sprintf("discover current project: %v", err),
			AffectedActions: []string{"Current-project inspection", "Project Pack lifecycle actions"},
		})
		return dashboard, nil
	}

	request := capabilitypack.ProjectStatusRequest{
		ProjectRoot: projectRoot,
		PackyHome:   snapshot.PackyHome(),
		Adapters:    b.app.ProjectStatusAdapters(ctx, snapshot),
		Resolver:    b.app.ExecutableResolver(),
	}
	statusFacade := lifecycleFacade
	if lifecycleErr != nil {
		statusFacade, err = b.app.ProjectStatusFacade(ctx, snapshot)
	}
	var status capabilitypack.JSONProjectStatusReport
	if err == nil {
		status, err = statusFacade.InspectProjectStatus(ctx, request)
	}
	var interrupted capabilitypack.ProjectApplyInterruptedError
	if errors.As(err, &interrupted) {
		dashboard.Project = tui.Scope{Available: true, Root: projectRoot, Packs: catalogPacksForTUI(currentDetails, nil, nil), Interruption: tui.Interruption{
			Code: string(interrupted.FailureCode()), Cause: fmt.Sprintf("the %s of %s did not finish (journal %s)", interrupted.Operation, interrupted.PackID, interrupted.Journal), Remediation: capabilitypack.ProjectApplyInterruptedRemediation,
		}}
		return dashboard, nil
	}
	if err != nil {
		dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
			Cause:           fmt.Sprintf("inspect current project: %v", err),
			AffectedActions: []string{"Current-project status", "Project Pack lifecycle actions"},
		})
		return dashboard, nil
	}
	projectDetails := append([]capabilitypack.CatalogDetail(nil), currentDetails...)
	projectWithdrawn := make(map[string]bool)
	for _, packStatus := range status.Packs {
		packID := packStatus.Pack.ID
		if currentPackIDs[packID] || projectWithdrawn[packID] {
			continue
		}
		detail, detailErr := catalog.ResolveIntentDetailAt(ctx, packID, packStatus.Pack.Version, packStatus.Pack.CatalogRef)
		if detailErr != nil {
			dashboard.Setup.Blockers = append(dashboard.Setup.Blockers, tui.SetupBlocker{
				Cause: fmt.Sprintf("inspect retained project Pack %s: %v", packID, detailErr), AffectedActions: []string{"Current-project status", "Project Pack lifecycle actions"},
			})
			continue
		}
		projectDetails = append(projectDetails, detail)
		projectWithdrawn[packID] = true
	}
	dashboard.Project = tui.Scope{Available: true, Root: projectRoot, Packs: catalogPacksForTUI(projectDetails, projectStatusesForTUI(status), projectWithdrawn)}
	return dashboard, nil
}

func (b *tuiBackend) Initialize(ctx context.Context, progress func(string)) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	result, err := initializeCatalog(ctx, b.app, "")
	if err != nil {
		return err
	}
	progress(result.summary())
	return nil
}

func catalogsForTUI(sources app.Sources) ([]tui.Catalog, error) {
	registrations, err := sources.Store.Registrations()
	if err != nil {
		return nil, err
	}
	selected := make(map[string]catalogstore.Snapshot, len(registrations))
	for _, snapshot := range append([]catalogstore.Snapshot{sources.Snapshot}, sources.Others...) {
		ref, err := app.SnapshotCatalogRef(snapshot)
		if err != nil {
			return nil, err
		}
		selected[ref.Repository] = snapshot
	}
	catalogs := make([]tui.Catalog, 0, len(registrations))
	for _, registration := range registrations {
		snapshot, ok := selected[registration.Repository.String()]
		if !ok {
			return nil, fmt.Errorf("catalog %s has no selected Catalog Snapshot", registration.Repository)
		}
		trust, workflow := catalogstore.TrustPolicyName(registration.Trust)
		_, weaker := registration.Trust.(catalogstore.AccessControlled)
		catalogs = append(catalogs, tui.Catalog{
			Repository:  registration.Repository.String(),
			Trust:       trust,
			WeakerTrust: weaker,
			Workflow:    workflow,
			SnapshotID:  snapshot.ID,
			Digest:      snapshot.Index.CatalogSHA256,
			Packs:       len(snapshot.Index.Packs),
		})
	}
	return catalogs, nil
}

func (b *tuiBackend) RefreshCatalogs(ctx context.Context, progress func(string)) ([]tui.CatalogRefresh, error) {
	store, _, err := registryStore(b.app)
	if err != nil {
		return nil, err
	}
	registrations, err := store.Registrations()
	if err != nil {
		return nil, err
	}
	refreshes := make([]tui.CatalogRefresh, 0, len(registrations))
	err = store.RefreshCatalogs(ctx, registrations, func(repository catalogstore.Repository) {
		progress("Acquiring the latest Catalog Snapshot of " + repository.String())
	}, func(refresh catalogstore.Refresh) error {
		refreshes = append(refreshes, tui.CatalogRefresh{Repository: refresh.Repository.String(), SnapshotID: refresh.SnapshotID, Changed: refresh.Changed, Err: refresh.Err})
		return ctx.Err()
	})
	return refreshes, err
}

func (b *tuiBackend) Preview(ctx context.Context, request tui.PreviewRequest) (tui.Preview, error) {
	operation := request.Operation
	if operation == "configure" && request.Selection.Mode == "custom" && len(request.Selection.Roots) == 0 {
		operation = "deactivate"
		if request.Scope == "project" {
			operation = "uninstall"
		}
	}
	surface := capabilitypack.Surface(request.Surface)
	if surface != "" {
		if err := capabilitypack.ValidateSurface(surface); err != nil {
			return tui.Preview{}, err
		}
	}
	if request.Scope == "project" {
		if request.ProjectRoot == "" {
			return tui.Preview{}, errors.New("project preview requires the current project root")
		}
		snapshot, projectRoot, err := b.requireCurrentProject(request.ProjectRoot)
		if err != nil {
			return tui.Preview{}, err
		}
		var recovery capabilitypack.ProjectRecovery
		if slices.Contains([]string{"install", "update", "configure", "uninstall"}, operation) {
			recovery, err = capabilitypack.RecoverProjectApply(ctx, capabilitypack.ProjectRecoveryRequest{ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: app.ProjectOfflineAdapter(""), Contract: b.app.ProjectContract()})
			if err != nil {
				return tui.Preview{}, err
			}
		}
		preview, err := b.previewProject(ctx, request, operation, surface, snapshot, projectRoot)
		preview.Recovery = projectRecoverySummary(recovery)
		return preview, err
	}
	if request.Scope != "global" {
		return tui.Preview{}, fmt.Errorf("preview scope %q is unsupported", request.Scope)
	}
	if operation == "check" {
		facade, err := b.app.ActivationFacade(ctx)
		if err != nil {
			return tui.Preview{}, err
		}
		snapshot, snapshotErr := b.app.Workstation().Resolve(workstation.Options{})
		if snapshotErr != nil {
			return tui.Preview{}, snapshotErr
		}
		selection, selectionErr := selectionForTUI(request.Selection)
		if selectionErr != nil {
			return tui.Preview{}, selectionErr
		}
		preview, previewErr := facade.PreviewControlledCheck(ctx, capabilitypack.ControlledCheckRequest{
			PackID: request.PackID, Surface: surface, PackyHome: snapshot.PackyHome(), Selection: selection,
		})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		return controlledCheckPreviewForTUI(preview, ""), nil
	}
	deps, err := b.app.PackActivation(ctx)
	if err != nil {
		return tui.Preview{}, err
	}
	plan, err := globalPlanForTUI(ctx, deps, operation, request.PackID, surface, request.Selection)
	if err != nil {
		return tui.Preview{}, err
	}
	preview := globalPreviewForTUI(newLifecyclePreviewReport(plan, true))
	preview.Operation = operation
	if operation == string(capabilitypack.OperationDeactivate) || operation == "configure" {
		preview.Selection = tui.Selection{Client: request.Selection.Client, Mode: request.Selection.Mode, Roots: slices.Clone(request.Selection.Roots)}
	}
	return preview, nil
}

func (b *tuiBackend) previewProject(ctx context.Context, request tui.PreviewRequest, operation string, surface capabilitypack.Surface, snapshot workstation.Snapshot, projectRoot string) (tui.Preview, error) {
	composition, err := b.app.Compose(ctx)
	if err != nil {
		return tui.Preview{}, err
	}
	facade := b.app.ProjectFacade(composition)
	switch operation {
	case "install":
		selection, selectionErr := selectionForTUI(request.Selection)
		if selectionErr != nil {
			return tui.Preview{}, selectionErr
		}
		preview, previewErr := projectinstall.Preview(ctx, b.app.ProjectInstall(composition, snapshot), projectinstall.InstallRequest{
			PackID: request.PackID, Surface: surface, ProjectRoot: projectRoot, Selection: selection,
		})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		return projectPreviewForTUI(preview, projectRoot, "install"), nil
	case "update", "configure":
		var selection *capabilitypack.ResourceSelection
		if operation == "configure" {
			selected, selectionErr := selectionForTUI(request.Selection)
			if selectionErr != nil {
				return tui.Preview{}, selectionErr
			}
			selection = &selected
		}
		preview, previewErr := projectinstall.PreviewUpdate(ctx, b.app.ProjectInstall(composition, snapshot), projectinstall.UpdateRequest{PackID: request.PackID, Surface: surface, ProjectRoot: projectRoot, Selection: selection})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		view := projectPreviewForTUI(preview, projectRoot, operation)
		if operation == "configure" {
			view.Selection = tui.Selection{Client: request.Selection.Client, Mode: request.Selection.Mode, Roots: slices.Clone(request.Selection.Roots)}
		}
		return view, nil
	case "activate":
		preview, previewErr := facade.PreviewProjectActivation(ctx, capabilitypack.ProjectActivationRequest{
			PackID: request.PackID, Surface: surface, ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot),
		})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		return projectActivationPreviewForTUI(preview, projectRoot), nil
	case "check":
		preview, previewErr := facade.PreviewControlledCheck(ctx, capabilitypack.ControlledCheckRequest{
			PackID: request.PackID, Surface: surface, ProjectRoot: projectRoot,
			PackyHome: snapshot.PackyHome(), Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot),
		})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		return controlledCheckPreviewForTUI(preview, projectRoot), nil
	case "deactivate":
		preview, previewErr := capabilitypack.PreviewProjectDeactivation(ctx, capabilitypack.ProjectDeactivationRequest{
			PackID: request.PackID, Surface: surface, ProjectRoot: projectRoot, Contract: b.app.ProjectContract(), PackyHome: snapshot.PackyHome(), Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot),
		})
		if previewErr != nil {
			return tui.Preview{}, previewErr
		}
		return projectDeactivationPreviewForTUI(preview, projectRoot), nil
	case "uninstall":
		preview, _, previewErr := b.previewProjectUninstall(ctx, snapshot, b.app.ProjectUninstall(snapshot), request.PackID, surface, projectRoot)
		return preview, previewErr
	default:
		return tui.Preview{}, fmt.Errorf("project preview operation %q is unsupported", operation)
	}
}

func (b *tuiBackend) Apply(ctx context.Context, request tui.ApplyRequest, progress func(tui.ApplyProgress)) (tui.ApplyResult, error) {
	if request.Preview.Scope == "project" {
		return b.applyProject(ctx, request, progress)
	}
	if request.Preview.Scope != "global" {
		return tui.ApplyResult{Stage: "revalidation"}, fmt.Errorf("TUI Apply scope %q is unsupported", request.Preview.Scope)
	}
	progress(tui.ApplyProgress{Phase: "revalidation"})
	if request.Preview.Operation == "check" {
		facade, err := b.app.ActivationFacade(ctx)
		if err != nil {
			return tui.ApplyResult{Stage: "revalidation"}, err
		}
		return b.applyGlobalControlledCheck(ctx, facade, request, progress)
	}
	deps, err := b.app.PackActivation(ctx)
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	surface := capabilitypack.Surface(request.Preview.Surface)
	plan, err := globalPlanForTUI(ctx, deps, request.Preview.Operation, request.Preview.PackID, surface, request.Preview.Selection)
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	if plan.ID() != request.Preview.ID || plan.Digest() != request.Preview.Digest {
		return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
	}
	approved := make([]capabilitypack.ConsentKind, 0, len(request.ApprovedPhases))
	for _, phase := range request.ApprovedPhases {
		approved = append(approved, capabilitypack.ConsentKind(phase))
	}
	consent, err := packactivation.Approve(plan, approved)
	if err != nil {
		return tui.ApplyResult{Stage: "approval"}, err
	}
	progress(tui.ApplyProgress{Phase: "apply"})
	applied, err := packactivation.Apply(ctx, deps, plan, consent)
	if err != nil {
		return tui.ApplyResult{Stage: "apply", Summary: lifecyclePastTense(request.Preview.Operation) + " stopped before verification"}, err
	}
	progress(tui.ApplyProgress{Phase: "verification"})
	return tui.ApplyResult{
		Stage: "verification", Verified: applied.Verified,
		Summary:        fmt.Sprintf("%s %s on %s", lifecyclePastTense(request.Preview.Operation), request.Preview.PackID, request.Preview.Surface),
		Details:        []string{fmt.Sprintf("%d projections owned", applied.Projections)},
		PendingActions: append([]string(nil), applied.PendingHumanActions...),
	}, nil
}

func (b *tuiBackend) applyProject(ctx context.Context, request tui.ApplyRequest, progress func(tui.ApplyProgress)) (tui.ApplyResult, error) {
	progress(tui.ApplyProgress{Phase: "revalidation"})
	snapshot, projectRoot, err := b.requireCurrentProject(request.Preview.ProjectRoot)
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	composition, err := b.app.Compose(ctx)
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	facade := b.app.ProjectFacade(composition)
	surface := capabilitypack.Surface(request.Preview.Surface)
	switch request.Preview.Operation {
	case "check":
		fresh, previewErr := facade.PreviewControlledCheck(ctx, capabilitypack.ControlledCheckRequest{
			PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot,
			PackyHome: snapshot.PackyHome(), Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot),
		})
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		if controlledCheckPreviewForTUI(fresh, projectRoot).Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved controlled check preview is stale; create a fresh preview")
		}
		if err := validateControlledCheckTUIRequest(request); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		evidence, recordErr := facade.RecordControlledCheck(ctx, fresh, controlledCheckResultValue(request.ControlledCheckResult))
		if recordErr != nil {
			return tui.ApplyResult{Stage: "apply", Summary: "Controlled runtime check was not recorded"}, recordErr
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		return tui.ApplyResult{Stage: "verification", Verified: evidence.State == capabilitypack.ControlledCheckCurrent, Summary: fmt.Sprintf("Recorded %s controlled runtime evidence for %s", request.ControlledCheckResult, request.Preview.PackID)}, nil
	case "install":
		selection, selectionErr := selectionForTUI(request.Preview.Selection)
		if selectionErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, selectionErr
		}
		deps := b.app.ProjectInstall(composition, snapshot)
		fresh, previewErr := projectinstall.Preview(ctx, deps, projectinstall.InstallRequest{PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot, Selection: selection})
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		freshView := projectPreviewForTUI(fresh, projectRoot, "install")
		if freshView.ID != request.Preview.ID || freshView.Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
		}
		if err := validateTUIApprovals(request.ApprovedPhases, freshView); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		applied, applyErr := projectinstall.Apply(ctx, deps, fresh, projectinstall.Approve(fresh, false))
		if applyErr != nil {
			return tui.ApplyResult{Stage: "apply", Summary: "Project installation stopped before verification"}, applyErr
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		result := tui.ApplyResult{Stage: "verification", Verified: applied.Status == projectinstall.Verified || applied.Status == projectinstall.NoOp, Summary: fmt.Sprintf("Installed %s in the current project", request.Preview.PackID), Details: []string{"Project installation verified separately from personal runtime activation"}, RuntimeActivation: "not required"}
		if capabilitypack.ProjectPackRequiresActivation(fresh.Lock, request.Preview.PackID, surface) {
			activation, activationErr := facade.PreviewProjectActivation(ctx, capabilitypack.ProjectActivationRequest{PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot)})
			if activationErr != nil {
				result.RuntimeActivation = "unknown"
				result.PendingActions = append(result.PendingActions, "Reload project status before personal activation: "+activationErr.Error())
			} else if activation.Disposition == capabilitypack.ProjectActivationPreviewable {
				result.RuntimeActivation = "not yet activated"
				result.FollowUpOperation = "activate"
			} else if activation.Disposition == capabilitypack.ProjectActivationBlocked {
				result.RuntimeActivation = "blocked"
				result.PendingActions = append(result.PendingActions, "Personal project activation is blocked")
			} else if activation.Disposition == capabilitypack.ProjectActivationInheritedGlobal {
				result.RuntimeActivation = "inherited from global activation"
			} else if activation.Disposition == capabilitypack.ProjectActivationConverged {
				result.RuntimeActivation = "active"
			}
		}
		return result, nil
	case "update", "configure":
		var selection *capabilitypack.ResourceSelection
		if request.Preview.Operation == "configure" {
			selected, selectionErr := selectionForTUI(request.Preview.Selection)
			if selectionErr != nil {
				return tui.ApplyResult{Stage: "revalidation"}, selectionErr
			}
			selection = &selected
		}
		deps := b.app.ProjectInstall(composition, snapshot)
		fresh, previewErr := projectinstall.PreviewUpdate(ctx, deps, projectinstall.UpdateRequest{PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot, Selection: selection})
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		freshView := projectPreviewForTUI(fresh, projectRoot, request.Preview.Operation)
		if freshView.ID != request.Preview.ID || freshView.Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
		}
		if err := validateTUIApprovals(request.ApprovedPhases, freshView); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		applied, applyErr := projectinstall.Apply(ctx, deps, fresh, projectinstall.Approve(fresh, slices.Contains(request.ApprovedPhases, "destructive-cleanup")))
		if applyErr != nil {
			return tui.ApplyResult{Stage: "apply", Summary: "Project update stopped before verification"}, applyErr
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		return tui.ApplyResult{Stage: "verification", Verified: applied.Status == projectinstall.Verified || applied.Status == projectinstall.NoOp, Summary: fmt.Sprintf("%s %s in the current project", lifecyclePastTense(request.Preview.Operation), request.Preview.PackID), Details: []string{"Reviewed project intent and personal runtime activation remain separate"}}, nil
	case "activate":
		adapter := b.app.ProjectRuntimeAdapter(ctx, surface, snapshot)
		fresh, previewErr := facade.PreviewProjectActivation(ctx, capabilitypack.ProjectActivationRequest{PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: adapter})
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		freshView := projectActivationPreviewForTUI(fresh, projectRoot)
		if freshView.ID != request.Preview.ID || freshView.Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
		}
		if err := validateTUIApprovals(request.ApprovedPhases, freshView); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		approvals := make([]capabilitypack.ProjectActivationApproval, 0, len(fresh.Categories))
		for _, category := range fresh.Categories {
			if category.ApprovalRequired {
				approvals = append(approvals, facade.ApproveProjectActivation(fresh, category.Kind))
			}
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		applied, applyErr := facade.ApplyProjectActivation(ctx, capabilitypack.ProjectActivationApplyRequest{Preview: fresh, Approvals: approvals, Adapter: adapter})
		if applyErr != nil {
			return tui.ApplyResult{Stage: "apply", Summary: "Personal project activation stopped before verification"}, applyErr
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		return tui.ApplyResult{Stage: "verification", Verified: applied.Status == "active", Summary: fmt.Sprintf("Personally activated %s for the current project", request.Preview.PackID), Details: []string{"Project installation remains independently installed"}}, nil
	case "deactivate":
		adapter := b.app.ProjectRuntimeAdapter(ctx, surface, snapshot)
		fresh, previewErr := capabilitypack.PreviewProjectDeactivation(ctx, capabilitypack.ProjectDeactivationRequest{
			PackID: request.Preview.PackID, Surface: surface, ProjectRoot: projectRoot, Contract: b.app.ProjectContract(), PackyHome: snapshot.PackyHome(), Adapter: adapter,
		})
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		freshView := projectDeactivationPreviewForTUI(fresh, projectRoot)
		if freshView.ID != request.Preview.ID || freshView.Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
		}
		if err := validateTUIApprovals(request.ApprovedPhases, freshView); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		applied, applyErr := capabilitypack.ApplyProjectDeactivation(ctx, capabilitypack.ProjectDeactivationApplyRequest{Preview: fresh, Adapter: adapter, DestructiveCleanupApproved: true})
		if applyErr != nil {
			return tui.ApplyResult{Stage: "apply", Summary: "Personal project deactivation stopped before verification"}, applyErr
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		return tui.ApplyResult{Stage: "verification", Verified: applied.Status == "inactive", Summary: fmt.Sprintf("Personally deactivated %s for the current project", request.Preview.PackID), Details: []string{"Project installation remains independently installed"}}, nil
	case "uninstall":
		deps := b.app.ProjectUninstall(snapshot)
		freshView, fresh, previewErr := b.previewProjectUninstall(ctx, snapshot, deps, request.Preview.PackID, surface, projectRoot)
		if previewErr != nil {
			return tui.ApplyResult{Stage: "revalidation"}, previewErr
		}
		if freshView.ID != request.Preview.ID || freshView.Digest != request.Preview.Digest {
			return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved preview is stale; create a fresh preview before Apply")
		}
		if err := validateTUIApprovals(request.ApprovedPhases, freshView); err != nil {
			return tui.ApplyResult{Stage: "approval"}, err
		}
		progress(tui.ApplyProgress{Phase: "apply"})
		stopped := tui.ApplyResult{Stage: "revalidation", Summary: "Project uninstall stopped before verification", PendingActions: []string{"Reload project status and create a fresh uninstall preview"}}
		if fresh.Disposition != capabilitypack.ProjectInstallPreviewable {
			return stopped, capabilitypack.ProjectUninstallNotActionableError{Disposition: fresh.Disposition}
		}
		if _, applyErr := projectinstall.ApplyUninstall(ctx, deps, fresh.Uninstall, projectinstall.ApproveUninstall(fresh.Uninstall)); applyErr != nil {
			var mutationErr capabilitypack.ProjectMutationError
			stopped.Stage, stopped.RollbackVerified = "apply", errors.As(applyErr, &mutationErr) && mutationErr.RollbackVerified
			return stopped, applyErr
		}
		if fresh.Deactivation.Disposition != capabilitypack.ProjectDeactivationConverged {
			if _, err := capabilitypack.ApplyProjectDeactivationAfterUninstall(ctx, fresh.Deactivation); err != nil {
				pending := "Personal runtime on " + string(fresh.Deactivation.Surface) + " still requires deactivation"
				return tui.ApplyResult{Stage: "verification", Summary: "Project Pack uninstalled with pending personal effects", PendingActions: []string{pending}}, err
			}
		}
		progress(tui.ApplyProgress{Phase: "verification"})
		summary := fmt.Sprintf("Uninstalled %s from %s in the current project", request.Preview.PackID, request.Preview.Surface)
		details := []string{"Personal runtime deactivation and selected-surface project removal verified", "Other installed surfaces remain independently installed"}
		if fresh.Uninstall.Scope == capabilitypack.ProjectUninstallPack {
			summary = fmt.Sprintf("Uninstalled %s from the current project", request.Preview.PackID)
			details = []string{"Personal runtime deactivation and complete project-owned removal verified"}
		}
		return tui.ApplyResult{Stage: "verification", Verified: true, Summary: summary, Details: details}, nil
	default:
		return tui.ApplyResult{Stage: "revalidation"}, fmt.Errorf("project Apply operation %q is unsupported", request.Preview.Operation)
	}
}

// projectPackUninstall is a TUI project uninstall: the uninstall of one
// surface together with the personal deactivation it requires.
type projectPackUninstall struct {
	Pack         capabilitypack.ProjectManifestPack
	Disposition  capabilitypack.ProjectInstallDisposition
	Uninstall    capabilitypack.ProjectUninstallPlan
	Deactivation capabilitypack.JSONProjectDeactivationPreview
	Effects      []capabilitypack.ProjectUninstallEffect
	Retained     []string
	Observation  string
}

func (b *tuiBackend) previewProjectUninstall(ctx context.Context, snapshot workstation.Snapshot, deps projectinstall.Deps, packID string, surface capabilitypack.Surface, projectRoot string) (tui.Preview, projectPackUninstall, error) {
	var plan projectPackUninstall
	if packID == "" || surface == "" {
		return tui.Preview{}, plan, errors.New("project Pack uninstall preview requires the Pack, surface, project root, contract store, Packy Home, and lifecycle adapters")
	}
	installation, err := capabilitypack.LoadProjectInstallation(deps.Contract, projectRoot)
	if err != nil {
		return tui.Preview{}, plan, err
	}
	index := slices.IndexFunc(installation.Manifest.Packs, func(pack capabilitypack.ProjectManifestPack) bool { return pack.ID == packID })
	if index < 0 {
		return tui.Preview{}, plan, fmt.Errorf("capability pack %q is not declared by this project installation", packID)
	}
	plan.Pack = installation.Manifest.Packs[index]
	plan.Deactivation, err = capabilitypack.PreviewProjectDeactivation(ctx, capabilitypack.ProjectDeactivationRequest{
		PackID: packID, Surface: surface, ProjectRoot: projectRoot, Contract: deps.Contract, PackyHome: deps.PackyHome, Adapter: b.app.ProjectRuntimeAdapter(ctx, surface, snapshot),
	})
	if err != nil {
		return tui.Preview{}, plan, err
	}
	plan.Uninstall, err = projectinstall.PreviewUninstall(ctx, deps, projectinstall.UninstallRequest{PackID: packID, Surface: surface, ProjectRoot: projectRoot})
	if err != nil {
		return tui.Preview{}, plan, err
	}
	if plan.Effects, err = plan.Uninstall.Effects(); err != nil {
		return tui.Preview{}, plan, err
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
	plan.Observation = sealProjectPackUninstall(plan)
	return projectUninstallPreviewForTUI(plan, projectRoot), plan, nil
}

// sealProjectPackUninstall is the digest that identifies plan to the TUI.
func sealProjectPackUninstall(plan projectPackUninstall) string {
	data, _ := json.Marshal(struct {
		ProjectRoot    string                                        `json:"project_root"`
		Pack           capabilitypack.ProjectManifestPack            `json:"pack"`
		Disposition    capabilitypack.ProjectInstallDisposition      `json:"disposition"`
		Uninstall      projectUninstallPreviewReport                 `json:"uninstall"`
		Deactivation   capabilitypack.JSONProjectDeactivationPreview `json:"deactivation"`
		ProjectEffects []capabilitypack.ProjectUninstallEffect       `json:"project_effects"`
		Retained       []string                                      `json:"retained"`
		Observation    string                                        `json:"observation"`
	}{
		Pack: plan.Pack, Disposition: plan.Disposition, Uninstall: newProjectUninstallPreviewReport(plan.Uninstall, true),
		Deactivation: plan.Deactivation, ProjectEffects: plan.Effects, Retained: plan.Retained,
	})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (b *tuiBackend) requireCurrentProject(expectedRoot string) (workstation.Snapshot, string, error) {
	snapshot, err := b.app.Workstation().Resolve(workstation.Options{})
	if err != nil {
		return workstation.Snapshot{}, "", err
	}
	currentDirectory, err := snapshot.CurrentDirectory()
	if err != nil {
		return workstation.Snapshot{}, "", fmt.Errorf("resolve the current Git project: %w", err)
	}
	projectRoot, err := b.app.ProjectContract().Root(currentDirectory)
	if err != nil {
		return workstation.Snapshot{}, "", fmt.Errorf("project actions are unavailable outside the current Git project: %w", err)
	}
	currentIdentity, currentErr := filepath.EvalSymlinks(projectRoot)
	expectedIdentity, expectedErr := filepath.EvalSymlinks(expectedRoot)
	if currentErr != nil || expectedErr != nil || filepath.Clean(currentIdentity) != filepath.Clean(expectedIdentity) {
		return workstation.Snapshot{}, "", fmt.Errorf("project action target %q is not the current Git project %q", expectedRoot, projectRoot)
	}
	return snapshot, projectRoot, nil
}

func globalPlanForTUI(ctx context.Context, deps packactivation.Deps, operation, packID string, surface capabilitypack.Surface, selection tui.Selection) (capabilitypack.ReconciliationPlan, error) {
	switch operation {
	case string(capabilitypack.OperationActivate):
		selected, err := selectionForTUI(selection)
		if err != nil {
			return capabilitypack.ReconciliationPlan{}, err
		}
		return packactivation.Preview(ctx, deps, capabilitypack.ActivationRequest{PackID: packID, Surface: surface, Selection: selected})
	case "configure":
		selected, err := selectionForTUI(selection)
		if err != nil {
			return capabilitypack.ReconciliationPlan{}, err
		}
		return packactivation.PreviewUpdate(ctx, deps, capabilitypack.UpdateRequest{PackID: packID, Surface: surface, Selection: &selected})
	case string(capabilitypack.OperationUpdate):
		return packactivation.PreviewUpdate(ctx, deps, capabilitypack.UpdateRequest{PackID: packID, Surface: surface})
	case string(capabilitypack.OperationDeactivate):
		resources, err := resourceIdentitiesFromTUI(selection.Roots)
		if err != nil {
			return capabilitypack.ReconciliationPlan{}, err
		}
		return packactivation.PreviewDeactivate(ctx, deps, capabilitypack.DeactivationRequest{PackID: packID, Surface: surface, Resources: resources})
	default:
		return capabilitypack.ReconciliationPlan{}, fmt.Errorf("preview operation %q is unsupported", operation)
	}
}

func lifecyclePastTense(operation string) string {
	switch operation {
	case "configure":
		return "Configured"
	case string(capabilitypack.OperationUpdate):
		return "Updated"
	case string(capabilitypack.OperationDeactivate):
		return "Deactivated"
	default:
		return "Activated"
	}
}

func selectionForTUI(selection tui.Selection) (capabilitypack.ResourceSelection, error) {
	result := capabilitypack.ResourceSelection{Client: selection.Client, Mode: capabilitypack.SelectionMode(selection.Mode), Roots: []capabilitypack.ResourceIdentity{}}
	for _, value := range selection.Roots {
		identity, err := capabilitypack.ParseResourceIdentity(value)
		if err != nil {
			return capabilitypack.ResourceSelection{}, err
		}
		result.Roots = append(result.Roots, identity)
	}
	return result, nil
}

func resourceIdentitiesFromTUI(values []string) ([]capabilitypack.ResourceIdentity, error) {
	result := make([]capabilitypack.ResourceIdentity, 0, len(values))
	for _, value := range values {
		identity, err := capabilitypack.ParseResourceIdentity(value)
		if err != nil {
			return nil, err
		}
		result = append(result, identity)
	}
	return result, nil
}

func globalPreviewForTUI(report lifecyclePreviewReport) tui.Preview {
	preview := tui.Preview{
		ID: report.PlanID, Digest: report.Digest, Operation: string(report.Operation), Disposition: string(report.Disposition),
		PackID: report.Pack, PackVersion: report.PackVersion, Surface: string(report.Surface), Scope: "global",
		Selection:      tui.Selection{Client: report.Selection.Client, Mode: string(report.Selection.Mode), Roots: resourceIdentitiesForTUI(report.Selection.Roots)},
		Diff:           tui.PreviewDiff{BaselineAvailable: report.ContractDiff.BaselineAvailable, UnavailableReason: report.ContractDiff.UnavailableReason, Added: report.ContractDiff.Added, Changed: report.ContractDiff.Changed, Removed: report.ContractDiff.Removed, Retained: report.ContractDiff.Retained},
		PendingActions: append([]string(nil), report.PendingHumanActions...),
	}
	preview.ResourceDefinitions = definitionSummaries(report.Contract.ResourceDefinitions)
	for _, resource := range report.ResourceGraph.Resources {
		preview.Resources = append(preview.Resources, tui.PreviewResource{
			Identity: resource.Resource.String(), Role: string(resource.Role), DependencyChain: resourceIdentitiesForTUI(resource.DependencyChain),
		})
	}
	for _, origin := range report.SensitiveEffects {
		for _, authority := range origin.PromptAuthorities {
			preview.Authorities = append(preview.Authorities, tui.PreviewAuthority{Resource: origin.Resource.String(), Detail: "prompt authority " + authority})
		}
		for _, authority := range origin.RuntimeAuthorities {
			preview.Authorities = append(preview.Authorities, tui.PreviewAuthority{Resource: origin.Resource.String(), Detail: fmt.Sprintf("runtime authority %s (%s)", authority.Kind, authority.Scope)})
		}
		for _, effect := range origin.RuntimeEffects {
			preview.Authorities = append(preview.Authorities, tui.PreviewAuthority{Resource: origin.Resource.String(), Detail: fmt.Sprintf("runtime effect %s (%s)", effect.Kind, effect.Scope)})
		}
	}
	for _, action := range report.MandatoryActions {
		preview.Effects = append(preview.Effects, tui.PreviewEffect{Kind: string(action.Kind), Target: action.Target, Description: action.Description})
	}
	for _, blocker := range report.Blockers {
		preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: string(blocker.Kind), Subject: blocker.Subject, Detail: blocker.Detail + "; " + blocker.Remediation})
	}
	for _, phase := range report.Phases {
		view := tui.PreviewPhase{Kind: string(phase.Kind), ApprovalRequired: phase.ApprovalRequired}
		for _, action := range phase.Actions {
			view.Actions = append(view.Actions, strings.TrimSpace(string(action.Kind)+" "+action.Target+" "+action.Description))
		}
		preview.Phases = append(preview.Phases, view)
	}
	return preview
}

func projectPreviewForTUI(report capabilitypack.ProjectInstallPlan, projectRoot, operation string) tui.Preview {
	surface := string(report.Surface)
	preview := tui.Preview{
		ResourceDefinitions: definitionSummaries(report.ResourceDefinitions),
		ID:                  report.Observation, Digest: report.Observation, Operation: operation, Disposition: string(report.Disposition),
		PackID: report.Pack.ID, PackVersion: report.Pack.Version, Surface: surface, Scope: "project",
		ProjectRoot:    projectRoot,
		Selection:      tui.Selection{Mode: string(report.Selection.Mode)},
		PendingActions: append([]string(nil), report.Requirements...),
	}
	coreEffects := []tui.PreviewEffect{
		{Kind: "project-manifest", Target: report.Manifest.Path, Description: fmt.Sprintf("write project Pack intent schema %d", report.Manifest.SchemaVersion)},
		{Kind: "project-lock", Target: report.Lock.Path, Description: fmt.Sprintf("write installed Pack receipts schema %d", report.Lock.SchemaVersion)},
		{Kind: "project-notices", Target: report.Notices.Path, Description: fmt.Sprintf("write %d legal notice contributions", len(report.Notices.Contributions))},
	}
	for _, effect := range coreEffects {
		if effect.Target == "" {
			continue
		}
		preview.Effects = append(preview.Effects, effect)
		if report.Disposition == capabilitypack.ProjectInstallConverged {
			preview.Diff.Retained = append(preview.Diff.Retained, effect.Target)
		} else {
			preview.Diff.Changed = append(preview.Diff.Changed, effect.Target)
		}
	}
	for _, resource := range report.Selection.Resources {
		preview.Resources = append(preview.Resources, tui.PreviewResource{
			Identity: resource.Resource.String(), Role: string(resource.Role), DependencyChain: resourceIdentitiesForTUI(resource.DependencyChain),
		})
		if report.Selection.Mode == capabilitypack.SelectionCustom && resource.Role == capabilitypack.ResourceRoleRoot {
			preview.Selection.Roots = append(preview.Selection.Roots, resource.Resource.String())
		}
	}
	for _, change := range report.SensitiveChanges {
		preview.Authorities = append(preview.Authorities, tui.PreviewAuthority{Resource: change.Resource.String(), Detail: string(change.Category) + " — " + change.Detail})
	}
	for _, projection := range report.Projections {
		kind := projection.Mode
		if kind == "" {
			kind = "project-projection"
		}
		description := "project projection for " + projection.Resource.String()
		if client := projection.ClientProjection; client != nil {
			description += fmt.Sprintf("; client=%s scope=project supported_scopes=%s", client.Client, strings.Join(client.Scopes, ", "))
		}
		preview.Effects = append(preview.Effects, tui.PreviewEffect{Kind: kind, Target: projection.Target, Description: description})
		switch projection.ObservedState {
		case "missing":
			preview.Diff.Added = append(preview.Diff.Added, projection.Target)
		case "owned", "installed":
			preview.Diff.Retained = append(preview.Diff.Retained, projection.Target)
		default:
			preview.Diff.Changed = append(preview.Diff.Changed, projection.Target)
		}
	}
	for _, retirement := range report.Retirements {
		preview.Effects = append(preview.Effects, tui.PreviewEffect{Kind: retirement.Mode, Target: retirement.Target, Description: "retire project projection for " + retirement.Resource.String()})
		preview.Diff.Removed = append(preview.Diff.Removed, retirement.Target)
	}
	for _, blocker := range report.Blockers {
		preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: blocker.Code, Subject: blocker.Resource.String(), Detail: blocker.Detail + "; " + blocker.Remediation})
	}
	actions := make([]string, 0, len(preview.Effects))
	destructiveActions := make([]string, 0, len(report.Retirements))
	for _, effect := range preview.Effects {
		action := strings.TrimSpace(effect.Kind + " " + effect.Target + " " + effect.Description)
		if strings.HasPrefix(effect.Description, "retire project projection") {
			destructiveActions = append(destructiveActions, action)
		} else {
			actions = append(actions, action)
		}
	}
	preview.Phases = []tui.PreviewPhase{{Kind: "project-" + operation, ApprovalRequired: report.Disposition == capabilitypack.ProjectInstallPreviewable, Actions: actions}}
	if len(destructiveActions) > 0 {
		preview.Phases = append(preview.Phases, tui.PreviewPhase{Kind: "destructive-cleanup", ApprovalRequired: report.Disposition == capabilitypack.ProjectInstallPreviewable, Actions: destructiveActions})
	}
	return preview
}

func projectDeactivationPreviewForTUI(report capabilitypack.JSONProjectDeactivationPreview, projectRoot string) tui.Preview {
	preview := tui.Preview{
		ID: report.Digest, Digest: report.Digest, Operation: "deactivate", Disposition: string(report.Disposition),
		PackID: report.Pack.ID, PackVersion: report.Pack.Version, Surface: string(report.Surface), Scope: "project", ProjectRoot: projectRoot,
		Selection: tui.Selection{Mode: "all"},
	}
	actions := []string{"remove personal activation consent"}
	for _, blocker := range report.Blockers {
		preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: blocker.Code, Subject: blocker.Resource.String(), Detail: blocker.Detail + "; " + blocker.Remediation})
	}
	preview.Phases = []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: report.Disposition == capabilitypack.ProjectDeactivationPreviewable, Actions: actions}}
	return preview
}

func projectUninstallPreviewForTUI(plan projectPackUninstall, projectRoot string) tui.Preview {
	report := plan.Uninstall
	preview := tui.Preview{
		ID: plan.Observation, Digest: plan.Observation, Operation: "uninstall", Disposition: string(plan.Disposition), PackID: plan.Pack.ID, PackVersion: plan.Pack.Version,
		Surface: string(plan.Uninstall.Surface), Scope: "project", ProjectRoot: projectRoot,
	}
	if preview.Surface == "" && len(plan.Pack.Surfaces) == 1 {
		preview.Surface = string(plan.Pack.Surfaces[0])
	}
	actions := make([]string, 0, len(plan.Effects)+1)
	for _, deactivation := range []capabilitypack.JSONProjectDeactivationPreview{plan.Deactivation} {
		if deactivation.Disposition != capabilitypack.ProjectDeactivationConverged {
			preview.PendingActions = append(preview.PendingActions, fmt.Sprintf("Personal activation consent on %s must be removed as part of this uninstall", deactivation.Surface))
			actions = append(actions, "remove personal activation consent")
		}
		for _, blocker := range deactivation.Blockers {
			preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: blocker.Code, Subject: blocker.Resource.String(), Detail: blocker.Detail + "; " + blocker.Remediation})
		}
	}
	for _, effect := range plan.Effects {
		preview.Effects = append(preview.Effects, tui.PreviewEffect{Kind: effect.Kind, Target: effect.Target, Description: effect.Description})
		if effect.Change == "removed" {
			preview.Diff.Removed = append(preview.Diff.Removed, effect.Target)
		} else {
			preview.Diff.Changed = append(preview.Diff.Changed, effect.Target)
		}
		actions = append(actions, strings.TrimSpace(effect.Kind+" "+effect.Target+" "+effect.Description))
	}
	preview.Diff.Retained = append(preview.Diff.Retained, plan.Retained...)
	for _, blocker := range report.Blockers {
		preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: blocker.Code, Subject: blocker.Resource.String(), Detail: blocker.Detail + "; " + blocker.Remediation})
	}
	preview.Phases = []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: preview.Disposition == string(capabilitypack.ProjectInstallPreviewable), Actions: actions}}
	return preview
}

func projectActivationPreviewForTUI(report capabilitypack.JSONProjectActivationPreview, projectRoot string) tui.Preview {
	preview := tui.Preview{
		ID: report.Digest, Digest: report.Digest, Operation: "activate", Disposition: string(report.Disposition),
		PackID: report.Pack.ID, PackVersion: report.Pack.Version, Surface: string(report.Surface), Scope: "project", ProjectRoot: projectRoot,
		Selection: tui.Selection{Mode: "all"},
	}
	for _, category := range report.Categories {
		phase := tui.PreviewPhase{Kind: string(category.Kind), ApprovalRequired: category.ApprovalRequired}
		for _, detail := range category.Details {
			action := detail.Resource.String() + " — " + detail.Detail
			phase.Actions = append(phase.Actions, action)
			preview.Authorities = append(preview.Authorities, tui.PreviewAuthority{Resource: detail.Resource.String(), Detail: string(category.Kind) + " — " + detail.Detail})
		}
		preview.Phases = append(preview.Phases, phase)
	}
	for _, effect := range report.RuntimeEffects {
		if effect.Conflict != "" {
			preview.Blockers = append(preview.Blockers, tui.PreviewBlocker{Kind: "runtime-conflict", Subject: effect.Resource.String(), Detail: effect.Conflict})
		}
	}
	return preview
}

func validateTUIApprovals(approved []string, preview tui.Preview) error {
	required := make([]string, 0)
	for _, phase := range preview.Phases {
		if phase.ApprovalRequired {
			required = append(required, phase.Kind)
		}
	}
	if !slices.Equal(approved, required) {
		return fmt.Errorf("approved effect classes %v do not match required classes %v", approved, required)
	}
	return nil
}

func controlledCheckPreviewForTUI(preview capabilitypack.ControlledCheckPreview, projectRoot string) tui.Preview {
	scope, disposition := "global", "applicable"
	if preview.Scope == capabilitypack.ControlledCheckProject {
		scope, disposition = "project", "previewable"
	}
	result := tui.Preview{
		ID: preview.ValidityIdentity, Digest: preview.ValidityIdentity, Operation: "check", Disposition: disposition,
		PackID: preview.Pack, PackVersion: preview.PackVersion, Surface: string(preview.Surface), Scope: scope,
		ProjectRoot: projectRoot, Selection: tui.Selection{Mode: "custom"},
		Instructions: append([]string(nil), preview.Instructions...), ValidityIdentity: preview.ValidityIdentity, ProjectionRevision: preview.ProjectionRevision,
		Phases: []tui.PreviewPhase{{Kind: "controlled-check", ApprovalRequired: true, Actions: []string{"record an explicit positive or negative personal result"}}},
	}
	for _, resource := range preview.Resources {
		identity := resource.String()
		result.Selection.Roots = append(result.Selection.Roots, identity)
		result.Resources = append(result.Resources, tui.PreviewResource{Identity: identity})
	}
	return result
}

func validateControlledCheckTUIRequest(request tui.ApplyRequest) error {
	if !slices.Equal(request.ApprovedPhases, []string{"controlled-check"}) {
		return fmt.Errorf("controlled runtime check requires the controlled-check approval")
	}
	if request.ControlledCheckResult != "positive" && request.ControlledCheckResult != "negative" {
		return fmt.Errorf("controlled runtime check result must be positive or negative")
	}
	return nil
}

func controlledCheckResultValue(result string) capabilitypack.ReadinessValue {
	if result == "positive" {
		return capabilitypack.ReadinessTrue
	}
	return capabilitypack.ReadinessFalse
}

func (b *tuiBackend) applyGlobalControlledCheck(ctx context.Context, facade capabilitypack.Facade, request tui.ApplyRequest, progress func(tui.ApplyProgress)) (tui.ApplyResult, error) {
	snapshot, err := b.app.Workstation().Resolve(workstation.Options{})
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	selection, err := selectionForTUI(request.Preview.Selection)
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	fresh, err := facade.PreviewControlledCheck(ctx, capabilitypack.ControlledCheckRequest{
		PackID: request.Preview.PackID, Surface: capabilitypack.Surface(request.Preview.Surface),
		PackyHome: snapshot.PackyHome(), Selection: selection,
	})
	if err != nil {
		return tui.ApplyResult{Stage: "revalidation"}, err
	}
	if fresh.ValidityIdentity != request.Preview.Digest {
		return tui.ApplyResult{Stage: "revalidation"}, errors.New("approved controlled check preview is stale; create a fresh preview")
	}
	if err := validateControlledCheckTUIRequest(request); err != nil {
		return tui.ApplyResult{Stage: "approval"}, err
	}
	progress(tui.ApplyProgress{Phase: "apply"})
	evidence, err := facade.RecordControlledCheck(ctx, fresh, controlledCheckResultValue(request.ControlledCheckResult))
	if err != nil {
		return tui.ApplyResult{Stage: "apply", Summary: "Controlled runtime check was not recorded"}, err
	}
	progress(tui.ApplyProgress{Phase: "verification"})
	return tui.ApplyResult{Stage: "verification", Verified: evidence.State == capabilitypack.ControlledCheckCurrent, Summary: fmt.Sprintf("Recorded %s controlled runtime evidence for %s", request.ControlledCheckResult, request.Preview.PackID)}, nil
}

func resourceIdentitiesForTUI(resources []capabilitypack.ResourceIdentity) []string {
	result := make([]string, 0, len(resources))
	for _, resource := range resources {
		result = append(result, resource.String())
	}
	return result
}

func healthForTUI(report setuphealth.Report) tui.Health {
	health := tui.Health{
		Status: report.Summary.Status, Passes: report.Summary.Passes,
		Warnings: report.Summary.Warnings, Failures: report.Summary.Failures,
		Checks: make([]tui.HealthCheck, 0, len(report.Checks)),
	}
	for _, check := range report.Checks {
		health.Checks = append(health.Checks, tui.HealthCheck{Name: check.Name, Severity: string(check.Severity), Detail: check.Detail})
	}
	return health
}

func catalogPacksForTUI(details []capabilitypack.CatalogDetail, statuses map[string]map[string]tui.SurfaceStatus, withdrawn map[string]bool) []tui.Pack {
	result := make([]tui.Pack, 0, len(details))
	for _, detail := range details {
		pack := detail.Pack
		view := tui.Pack{
			ID: pack.ID, Version: pack.Version, Description: pack.Description,
			Catalog:      pack.CatalogRef.Repository,
			CatalogState: "current",
			Requirements: append([]string(nil), pack.Requires.Tools...),
			Resources:    resourcesForTUI(detail),
			Exclusions:   exclusionsForTUI(pack),
		}
		if withdrawn[pack.ID] {
			view.CatalogState = "retained"
		}
		for _, surface := range capabilitypack.SupportedSurfaces() {
			supported := !withdrawn[pack.ID] && slices.Contains(pack.Surfaces, surface)
			status := tui.SurfaceStatus{Name: string(surface), Supported: supported}
			if supported {
				status.Configured, status.Authorized, status.Usable = "no", "no", "no"
				view.Surfaces = append(view.Surfaces, string(surface))
			}
			if observed, ok := statuses[pack.ID][string(surface)]; ok {
				status = observed
				status.Supported = supported
				if status.Installation != "" && status.InstalledVersion != "" {
					status.UpdateAvailable = capabilitypack.ProjectUpdateAvailable(capabilitypack.ProjectInstallationState(status.Installation), status.InstalledVersion, pack.Version)
				}
			}
			view.SurfaceStatuses = append(view.SurfaceStatuses, status)
		}
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func resourcesForTUI(detail capabilitypack.CatalogDetail) []tui.Resource {
	definitions := map[string][]string{}
	for _, surface := range detail.Pack.Surfaces {
		for _, definition := range capabilitypack.ResourceDefinitionsFor(detail.Pack, surface) {
			definitions[definition.Resource.String()] = append(definitions[definition.Resource.String()], definition.Summary())
		}
	}
	raw := make(map[string]capabilitypack.Resource, len(detail.Pack.Resources))
	for _, resource := range detail.Pack.Resources {
		raw[resource.Kind+":"+resource.ID] = resource
	}
	result := make([]tui.Resource, 0, len(detail.ResourceInventory))
	for _, resource := range detail.ResourceInventory {
		identity := resource.Resource.String()
		requirements := make([]string, 0, len(resource.Dependencies)+len(resource.Notices))
		for _, dependency := range resource.Dependencies {
			requirements = append(requirements, dependency.String())
		}
		for _, notice := range resource.Notices {
			requirements = append(requirements, notice.String())
		}
		manifestResource := raw[identity]
		closures := make(map[string][]string)
		if resource.Role == capabilitypack.ResourceInventoryRoleOperational {
			for _, surface := range detail.Pack.Surfaces {
				graph := capabilitypack.ResourceGraphForSurface(detail.Pack, capabilitypack.ResourceSelection{
					Mode: capabilitypack.SelectionCustom, Roots: []capabilitypack.ResourceIdentity{resource.Resource},
				}, surface, false)
				for _, fact := range graph.Resources {
					closures[string(surface)] = append(closures[string(surface)], fact.Resource.String())
				}
			}
		}
		var clients []tui.ClientProjection
		requirements = append(requirements, manifestResource.RequiresTools...)
		for _, binding := range manifestResource.Bindings {
			if projection := binding.ClientProjection; projection != nil {
				clients = append(clients, tui.ClientProjection{Surface: string(binding.Surface), Client: projection.Client, Scopes: slices.Clone(projection.Scopes)})
				requirements = append(requirements, fmt.Sprintf("%s custom-agent client: %s; scope: %s", binding.Surface, projection.Client, strings.Join(projection.Scopes, ", ")))
			}
		}
		result = append(result, tui.Resource{
			Identity: identity, Description: resource.Description, Role: string(resource.Role), Definitions: definitions[identity],
			Requirements: requirements, Conflicts: append([]string(nil), manifestResource.Conflicts...),
			SurfaceCapabilities: surfaceCapabilitiesForTUI(manifestResource),
			ClientProjections:   clients,
			SelectionClosures:   closures,
		})
	}
	return result
}

func surfaceCapabilitiesForTUI(resource capabilitypack.Resource) []tui.SurfaceCapability {
	var result []tui.SurfaceCapability
	for _, binding := range resource.Bindings {
		for _, capability := range binding.Capabilities {
			view := tui.SurfaceCapability{Surface: string(binding.Surface), Type: string(capability.Type)}
			if capability.ExternalExecutableAcquisition != nil {
				view.Tool = capability.ExternalExecutableAcquisition.Tool
			}
			result = append(result, view)
		}
	}
	return result
}

func exclusionsForTUI(pack capabilitypack.Pack) []tui.Exclusion {
	result := []tui.Exclusion{}
	for _, resource := range pack.Resources {
		for _, exclusion := range resource.SurfaceExclusions {
			result = append(result, tui.Exclusion{
				ID: resource.Kind + ":" + resource.ID, Surface: string(exclusion.Surface),
				Mode: exclusion.Mode, Code: exclusion.Code, Reason: exclusion.Reason,
			})
		}
	}
	return result
}

func globalStatusesForTUI(report capabilitypack.StatusReport) map[string]map[string]tui.SurfaceStatus {
	result := make(map[string]map[string]tui.SurfaceStatus)
	for _, entry := range report.Entries {
		status := tui.SurfaceStatus{
			Name: string(entry.Surface), Supported: true,
			Active: entry.IntentPresent && entry.Intent.Active, UpdateAvailable: entry.UpdateActionAvailable,
			CatalogUpdateAvailable:         entry.UpdateAvailable,
			InstalledVersion:               entry.Intent.Version,
			Selection:                      tui.Selection{Client: entry.Intent.Selection.Client, Mode: string(entry.Intent.Selection.Mode), Roots: resourceIdentitiesForTUI(entry.Intent.Selection.Roots)},
			HistoricalEvidenceMessage:      entry.HistoricalEvidence.Message,
			Configured:                     readinessForTUI(entry.Readiness.Configured),
			Authorized:                     readinessForTUI(entry.Readiness.Authorized),
			Usable:                         readinessForTUI(entry.Readiness.Usable),
			ControlledCheckActionAvailable: entry.ControlledCheckActionAvailable,
			ControlledCheckState:           string(entry.ControlledCheck.State), ControlledCheckResult: string(entry.ControlledCheck.Result), ControlledCheckObserved: entry.ControlledCheck.ObservedAt, ControlledCheckIdentity: entry.ControlledCheck.ValidityIdentity,
			Blockers: append([]string(nil), entry.Blockers...), PendingActions: append([]string(nil), entry.PendingHumanActions...), Evidence: append([]string(nil), entry.Evidence...),
			Conditions: readinessConditionsForTUI(entry.Conditions),
		}
		for _, projection := range entry.ProjectionDetails {
			if projection.Owner == "packy" {
				status.Ownership++
				if projection.Health != capabilitypack.ProjectionVerified {
					status.Drift++
				}
			}
		}
		if result[entry.Pack.ID] == nil {
			result[entry.Pack.ID] = make(map[string]tui.SurfaceStatus)
		}
		result[entry.Pack.ID][string(entry.Surface)] = status
	}
	return result
}

func projectStatusesForTUI(report capabilitypack.JSONProjectStatusReport) map[string]map[string]tui.SurfaceStatus {
	result := make(map[string]map[string]tui.SurfaceStatus)
	for _, entry := range report.Packs {
		selection := entry.Pack.Selection
		for _, intent := range entry.Pack.SurfaceIntents {
			if intent.Surface == entry.Surface {
				selection = intent.Selection
				break
			}
		}
		status := tui.SurfaceStatus{
			Name: string(entry.Surface), Supported: true,
			Installation: string(entry.Installation), Runtime: string(entry.Runtime), Active: entry.Runtime == capabilitypack.ProjectRuntimeActive || entry.Runtime == capabilitypack.ProjectRuntimeInheritedGlobal,
			InstalledVersion: entry.Pack.Version,
			Selection:        tui.Selection{Client: selection.Client, Mode: string(selection.Mode), Roots: resourceIdentitiesForTUI(selection.Roots)},
			Configured:       string(entry.Readiness.Configured), Authorized: string(entry.Readiness.Authorized), Usable: string(entry.Readiness.Usable),
			ControlledCheckActionAvailable: entry.ControlledCheckActionAvailable,
			ControlledCheckState:           string(entry.ControlledCheck.State), ControlledCheckResult: string(entry.ControlledCheck.Result), ControlledCheckObserved: entry.ControlledCheck.ObservedAt, ControlledCheckIdentity: entry.ControlledCheck.ValidityIdentity,
			Ownership: len(entry.Projections), PendingActions: append([]string(nil), entry.PendingHumanActions...), Evidence: append([]string(nil), entry.Evidence...),
			Conditions: readinessConditionsForTUI(entry.Conditions),
		}
		for _, blocker := range entry.Blockers {
			status.Blockers = append(status.Blockers, blocker.Code+": "+blocker.Detail)
		}
		for _, projection := range entry.Projections {
			if projection.Health != "verified" {
				status.Drift++
			}
		}
		if result[entry.Pack.ID] == nil {
			result[entry.Pack.ID] = make(map[string]tui.SurfaceStatus)
		}
		result[entry.Pack.ID][string(entry.Surface)] = status
	}
	return result
}

func readinessForTUI(value capabilitypack.ReadinessValue) string {
	return string(value)
}

func readinessConditionsForTUI(values []capabilitypack.ReadinessCondition) []tui.ReadinessCondition {
	result := make([]tui.ReadinessCondition, 0, len(values))
	for _, value := range values {
		resource := ""
		if value.Scope.Resource != nil {
			resource = value.Scope.Resource.String()
		}
		result = append(result, tui.ReadinessCondition{
			Type: string(value.Type), Scope: string(value.Scope.Kind), Pack: value.Scope.Pack, Surface: string(value.Scope.Surface), Resource: resource,
			Dimension: string(value.Dimension), Value: string(value.Value), Reason: string(value.Reason), Message: value.Message,
			Evidence: append([]string(nil), value.Evidence...), ObservedAt: value.Freshness.ObservedAt, ValidityIdentity: value.Freshness.ValidityIdentity,
		})
	}
	return result
}

func definitionSummaries(definitions []capabilitypack.ResourceDefinition) []string {
	result := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		result = append(result, definition.Summary())
	}
	return result
}
