package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/engrambin"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/reportredaction"
	"github.com/yersonargotev/packy/internal/skilldiscovery"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/toolbin"
	packyversion "github.com/yersonargotev/packy/internal/version"
	"github.com/yersonargotev/packy/internal/workstation"
)

const verboseLifecycleUsage = "Print the complete lifecycle evidence instead of the Lifecycle summary"

func newPackUninstallCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface string
	var dryRun, force bool
	var jsonOutput, verbose bool
	cmd := &cobra.Command{
		Use:   "uninstall <pack>",
		Short: "Uninstall exact owned projections from the current Git project",
		Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, true, "uninstall")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if runErr != nil {
					runErr = projectLifecycleFailure(cmd, jsonOutput, "uninstall", "command", runErr)
				}
			}()
			snapshot, err := workstationResolver.Resolve(workstation.Options{})
			if err != nil {
				return err
			}
			projectRoot, err := currentProjectRoot(snapshot)
			if err != nil {
				return err
			}
			if err := recoverProjectApply(cmd, snapshot, projectRoot, dryRun, jsonOutput); err != nil {
				return err
			}
			adapters := projectUninstallAdapters()
			report, err := capabilitypack.PreviewProjectUninstall(cmd.Context(), capabilitypack.ProjectUninstallRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), ProjectRoot: projectRoot, Force: force, ObservedAt: opts.Clock()}, adapters)
			if err != nil {
				return err
			}
			if report.Disposition == capabilitypack.ProjectInstallConverged {
				return renderProjectUninstallNoOp(cmd, report, jsonOutput)
			}
			surfaces := report.Pack.Surfaces
			if report.Scope == capabilitypack.ProjectUninstallSurface {
				surfaces = []capabilitypack.Surface{report.Surface}
			}
			outputReport := report
			outputReport.DryRun = dryRun
			defer func() { runErr = withPreview(runErr, outputReport) }()
			deactivations, err := previewProjectUninstallDeactivations(cmd, opts, snapshot, args[0], surfaces, projectRoot, dryRun, jsonOutput, verbose)
			if err != nil {
				return err
			}
			if !jsonOutput {
				if err := renderProjectUninstallPreview(cmd, report, dryRun, verbose); err != nil {
					return err
				}
			}
			if report.Disposition == capabilitypack.ProjectInstallBlocked {
				return capabilitypack.ProjectUninstallNotActionableError{Disposition: report.Disposition}
			}
			if dryRun {
				return encodeJSONWhen(cmd, jsonOutput, outputReport)
			}
			approver := newApprover(cmd, opts.Terminal)
			if err := approver.ready(); err != nil {
				return err
			}
			for _, deactivation := range deactivations {
				if err := approveProjectDeactivation(approver, deactivation); err != nil {
					return err
				}
			}
			prompt := fmt.Sprintf("Approve project surface uninstall for exact preview %s?", report.Observation)
			if report.Scope == capabilitypack.ProjectUninstallPack {
				prompt = fmt.Sprintf("Approve complete project Pack uninstall for exact preview %s?", report.Observation)
			}
			approved, err := approver.approve(prompt)
			if err != nil {
				return err
			}
			if !approved {
				return approvalDeclined("project uninstall was not approved")
			}
			result, err := capabilitypack.ApplyProjectUninstall(cmd.Context(), capabilitypack.ProjectUninstallApplyRequest{Preview: report, PackyHome: snapshot.PackyHome(), Adapters: adapters})
			if err != nil {
				return err
			}
			if !jsonOutput {
				if verbose {
					_, err = fmt.Fprintln(cmd.OutOrStdout(), "Verified project uninstall")
				} else {
					err = renderProjectUninstallResultSummary(cmd, report, result)
				}
				if err != nil {
					return err
				}
			}
			for _, deactivation := range deactivations {
				deactivated, err := capabilitypack.ApplyProjectDeactivationAfterUninstall(cmd.Context(), deactivation)
				if err != nil {
					return fmt.Errorf("project uninstall verified, but personal project deactivation on %s is still pending: %w", deactivation.Surface, err)
				}
				if !jsonOutput {
					if err := renderProjectDeactivationResult(cmd, deactivation, deactivated, false, verbose); err != nil {
						return err
					}
				}
			}
			return encodeJSONWhen(cmd, jsonOutput, result)
		},
	}
	cmd.Flags().StringVar(&surface, "surface", "", "Remove only one installed CLI surface (claude or agents)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview every exact removal without mutation")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	cmd.Flags().BoolVar(&force, "force", false, "Remove drifted paths proven to belong to this installed Pack receipt")
	cmd.Flags().BoolVar(&verbose, "verbose", false, verboseLifecycleUsage)
	addYesFlag(cmd)
	return cmd
}

func renderProjectUninstallNoOp(cmd *cobra.Command, report capabilitypack.JSONProjectUninstallPreview, jsonOutput bool) error {
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(capabilitypack.ProjectUninstallApplyResult{SchemaVersion: 2, Report: "project-uninstall-apply", Status: "no-op", Observation: report.Observation})
	}
	location := ""
	if report.Surface != "" {
		location = " on " + string(report.Surface)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s is not installed%s in the project; no changes\n", report.Pack.ID, location)
	return err
}

func previewProjectUninstallDeactivations(cmd *cobra.Command, opts Options, snapshot workstation.Snapshot, packID string, surfaces []capabilitypack.Surface, projectRoot string, dryRun, jsonOutput, verbose bool) ([]capabilitypack.JSONProjectDeactivationPreview, error) {
	var deactivations []capabilitypack.JSONProjectDeactivationPreview
	for _, projectSurface := range surfaces {
		adapter := projectRuntimeAdapter(cmd.Context(), opts, projectSurface, snapshot)
		preview, previewErr := capabilitypack.PreviewProjectDeactivation(cmd.Context(), capabilitypack.ProjectDeactivationRequest{
			PackID: packID, Surface: projectSurface, ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: adapter,
		})
		if previewErr != nil {
			return nil, previewErr
		}
		if preview.Disposition == capabilitypack.ProjectDeactivationConverged {
			continue
		}
		if !jsonOutput {
			if err := renderProjectDeactivationPreview(cmd, preview, dryRun, verbose); err != nil {
				return nil, err
			}
		}
		if preview.Disposition == capabilitypack.ProjectDeactivationBlocked {
			output := preview
			output.DryRun = dryRun
			return nil, withPreview(failurecode.Error{Code: failurecode.PlanBlocked, Message: "personal project deactivation is blocked"}, output)
		}
		deactivations = append(deactivations, preview)
	}
	return deactivations, nil
}

func renderProjectUninstallPreview(cmd *cobra.Command, report capabilitypack.JSONProjectUninstallPreview, dryRun, verbose bool) error {
	subject, scope := "Project uninstall", "surface "+string(report.Surface)
	if report.Scope == capabilitypack.ProjectUninstallPack {
		subject, scope = "Complete project Pack uninstall", "complete pack"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\nProject root: %s\nPack: %s %s\nScope: %s\n", previewHeader(subject, dryRun), report.ProjectRoot, report.Pack.ID, report.Pack.Version, scope); err != nil {
		return err
	}
	forced := make(map[string]bool, len(report.ForcedRemovals))
	for _, projection := range report.ForcedRemovals {
		forced[string(projection.Surface)+"\x00"+projection.Resource.String()+"\x00"+projection.Target] = true
		label := "Remove drifted projection"
		if projection.Health == "missing" {
			label = "Forget missing projection"
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: %s -> %s mode=%s health=%s\n", label, projection.Resource, projection.Target, projection.Mode, projection.Health); err != nil {
			return err
		}
	}
	var removals []capabilitypack.ProjectProjectionStatus
	for _, projection := range report.Projections {
		if !forced[string(projection.Surface)+"\x00"+projection.Resource.String()+"\x00"+projection.Target] {
			removals = append(removals, projection)
		}
	}
	if !verbose && len(removals) > summaryListLimit {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Remove projections: %s (--verbose for the list)\n", countProjectionStatuses(removals, "from")); err != nil {
			return err
		}
		removals = nil
	}
	for _, projection := range removals {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Remove projection: %s -> %s mode=%s health=%s\n", projection.Resource, projection.Target, projection.Mode, projection.Health); err != nil {
			return err
		}
	}
	for _, contract := range report.Contracts {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Remove project contract contribution: %s\n", contract); err != nil {
			return err
		}
	}
	if len(report.Blockers) == 0 {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Blockers: none"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Blockers:"); err != nil {
			return err
		}
		for _, blocker := range report.Blockers {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  - %s: %s; remediation: %s\n", blocker.Code, blocker.Detail, blocker.Remediation); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Disposition: %s\n", report.Disposition)
	return err
}

func newPackInstallCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface, client string
	var dryRun bool
	var jsonOutput, verbose bool
	var aliasValues []string
	var resourceValues []string
	cmd := &cobra.Command{
		Use:   "install <pack>",
		Short: "Install a capability pack in the current Git project",
		Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, true, "install")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if runErr != nil {
					runErr = projectLifecycleFailure(cmd, jsonOutput, "install", "command", runErr)
				}
			}()
			aliases, err := parseSurfaceAliases(aliasValues)
			if err != nil {
				return err
			}
			selection, err := parseResourceSelection(resourceValues, client)
			if err != nil {
				return err
			}
			snapshot, err := workstationResolver.Resolve(workstation.Options{})
			if err != nil {
				return err
			}
			projectRoot, err := currentProjectRoot(snapshot)
			if err != nil {
				return err
			}
			if surface == "" {
				return usageErrorf("--surface is required when installing a pack")
			}
			if err := recoverProjectApply(cmd, snapshot, projectRoot, dryRun, jsonOutput); err != nil {
				return err
			}
			composition, err := resolvePackComposition(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			facade := capabilitypack.NewFacade(composition.catalog, capabilitypack.WithClock(opts.Clock), capabilitypack.WithActivation(capabilitypack.NewFileActivationStore(composition.state.File()), nil), capabilitypack.WithExternalEffects(composition.tools, nil, nil))
			adapter := projectInstallAdapter(capabilitypack.Surface(surface), composition.catalogRoot, composition.skills.Root(), composition.agents.RolesDir())
			report, err := facade.PreviewProjectInstall(cmd.Context(), capabilitypack.ProjectInstallRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Selection: selection, Aliases: aliases}, adapter)
			if err != nil {
				return err
			}
			outputReport := report
			outputReport.DryRun = dryRun
			defer func() { runErr = withPreview(runErr, outputReport) }()
			if !jsonOutput {
				if err := renderProjectInstallPreview(cmd, report, "Project install", dryRun, verbose); err != nil {
					return err
				}
			}
			if report.Disposition == capabilitypack.ProjectInstallBlocked {
				return capabilitypack.ProjectInstallNotActionableError{Disposition: report.Disposition}
			}
			if dryRun {
				return encodeJSONWhen(cmd, jsonOutput, outputReport)
			}
			if report.Disposition == capabilitypack.ProjectInstallConverged {
				return renderProjectNoOp(cmd, report, jsonOutput, verbose)
			}
			approver := newApprover(cmd, opts.Terminal)
			if err := approver.ready(); err != nil {
				return err
			}
			approved, err := approver.approve(fmt.Sprintf("Approve project installation for exact preview %s?", report.Observation))
			if err != nil {
				return err
			}
			if !approved {
				return approvalDeclined("project installation was not approved")
			}
			result, err := facade.ApplyProjectInstall(cmd.Context(), capabilitypack.ProjectInstallApplyRequest{Preview: report, PackyHome: snapshot.PackyHome(), Adapter: adapter})
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
			}
			if !verbose {
				if err := renderProjectInstallResultSummary(cmd, report, result, "Installed", opts.localCandidate == nil); err != nil || result.Status == "no-op" || opts.localCandidate != nil {
					return err
				}
				return offerProjectActivation(cmd, opts, facade, report, projectRoot, snapshot.PackyHome(), projectRuntimeAdapter(cmd.Context(), opts, report.Surface, snapshot), verbose)
			}
			if result.Status == "no-op" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "Verified no-op: the exact project installation is already present")
			} else {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "Verified project installation")
			}
			if err != nil || jsonOutput || result.Status == "no-op" || len(args) == 0 || opts.localCandidate != nil {
				return err
			}
			if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Readiness: configured=%s, authorized=%s, usable=%s\n", result.Readiness.Configured, result.Readiness.Authorized, result.Readiness.Usable); err != nil {
				return err
			}
			if err = renderReadinessConditions(cmd.OutOrStdout(), result.Conditions); err != nil {
				return err
			}
			return offerProjectActivation(cmd, opts, facade, report, projectRoot, snapshot.PackyHome(), projectRuntimeAdapter(cmd.Context(), opts, report.Surface, snapshot), verbose)
		},
	}
	cmd.Flags().StringVar(&client, "client", "", "Explicit custom-agent client (codex; global scope only)")
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview the project contract and projections without mutation")
	cmd.Flags().StringArrayVar(&aliasValues, "alias", nil, "Set a project surface alias (<kind>:<logical-id>=<host-name>); repeatable")
	cmd.Flags().StringArrayVar(&resourceValues, "resource", nil, "Select one operational project resource (<kind>:<id>); repeatable")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	cmd.Flags().BoolVar(&verbose, "verbose", false, verboseLifecycleUsage)
	addYesFlag(cmd)
	return cmd
}

func renderProjectNoOp(cmd *cobra.Command, report capabilitypack.JSONProjectInstallPreview, jsonOutput, verbose bool) error {
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(capabilitypack.ProjectInstallApplyResult{
			SchemaVersion: 2,
			Report:        "project-install-apply",
			Status:        "no-op",
			Observation:   report.Observation,
			Readiness:     report.ExpectedReadiness,
			Conditions:    report.Conditions,
		})
	}
	if !verbose {
		return nil
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), "Verified no-op: the exact project installation is already present")
	return err
}

func offerProjectActivation(cmd *cobra.Command, opts Options, facade capabilitypack.Facade, install capabilitypack.JSONProjectInstallPreview, projectRoot, packyHome string, adapter capabilitypack.SurfaceAdapter, verbose bool) error {
	if !capabilitypack.ProjectPackRequiresActivation(install.Lock, install.Pack.ID, install.Surface) {
		return nil
	}
	preview, err := facade.PreviewProjectActivation(cmd.Context(), capabilitypack.ProjectActivationRequest{
		PackID: install.Pack.ID, Surface: install.Surface, ProjectRoot: projectRoot, PackyHome: packyHome, Adapter: adapter,
	})
	if err != nil {
		return err
	}
	if !preview.RuntimeRequired || preview.Disposition == capabilitypack.ProjectActivationConverged {
		return nil
	}
	if preview.Disposition == capabilitypack.ProjectActivationInheritedGlobal || preview.Disposition == capabilitypack.ProjectActivationBlocked {
		if err := renderProjectActivationPreview(cmd, preview, verbose); err != nil {
			return err
		}
		if preview.Disposition == capabilitypack.ProjectActivationBlocked {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Project installation remains installed; personal runtime readiness is blocked by the activation scope conflict")
			return err
		}
		return nil
	}
	if err := renderProjectActivationPreview(cmd, preview, verbose); err != nil {
		return err
	}
	approved, err := newApprover(cmd, opts.Terminal).approve("Continue with the separately previewed personal project activation?")
	if err != nil {
		return err
	}
	if !approved {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Project installation remains installed; activate later with `packy activate %s --surface %s --project`\n", preview.Pack.ID, preview.Surface)
		return err
	}
	return approveAndApplyProjectActivation(cmd, opts, facade, preview, adapter, false, verbose, "project installation succeeded but activation was cancelled")
}

func renderProjectInstallPreview(cmd *cobra.Command, report capabilitypack.JSONProjectInstallPreview, subject string, dryRun, verbose bool) error {
	if !verbose {
		return renderProjectInstallSummary(cmd, report, subject, dryRun)
	}
	if err := renderResourceDefinitions(cmd.OutOrStdout(), report.ResourceDefinitions); err != nil {
		return err
	}
	header := previewHeader(subject, dryRun)
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\nProject root: %s\nPack: %s %s\nSurface: %s\nSelection: %s (%d resources)\nManifest: %s (schema %d)\nLock: %s (schema %d)\nNotices: %s (%d contributions)\n", header, report.ProjectRoot, report.Pack.ID, report.Pack.Version, report.Surface, report.Selection.Mode, len(report.Selection.Resources), report.Manifest.Path, report.Manifest.SchemaVersion, report.Lock.Path, report.Lock.SchemaVersion, report.Notices.Path, len(report.Notices.Contributions)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Reviewed Pack: %s@%s\nLock receipt: %d resources, %d projections\n", report.Pack.ID, report.Pack.Version, len(report.Lock.ResourceGraph.Resources), len(report.Lock.Projections)); err != nil {
		return err
	}
	if err := writeCatalogDisclosure(cmd.OutOrStdout(), report.Catalog); err != nil {
		return err
	}
	for _, projection := range report.Projections {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Projection: %s -> %s mode=%s observed=%s\n", projection.Resource, projection.Target, projection.Mode, projection.ObservedState); err != nil {
			return err
		}
		if client := projection.ClientProjection; client != nil {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Custom-agent projection: %s client=%s scope=project supported_scopes=%s\n", projection.Resource, client.Client, strings.Join(client.Scopes, ", ")); err != nil {
				return err
			}
		}
	}
	for _, projection := range report.Retirements {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Retirement: %s -> %s observed=%s\n", projection.Resource, projection.Target, projection.ObservedState); err != nil {
			return err
		}
	}
	for _, change := range report.SensitiveChanges {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Sensitive change: %s %s on %s (%s); %s\n", change.Change, change.Resource, change.Surface, change.Category, change.Detail); err != nil {
			return err
		}
	}
	for _, contribution := range report.Notices.Contributions {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Legal contribution: %s license=%s attribution=%s\n", contribution.Resource, contribution.License, contribution.Attribution); err != nil {
			return err
		}
	}
	requirements := report.Requirements
	if len(requirements) == 0 {
		requirements = []string{"none"}
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Requirements: %s\n", strings.Join(requirements, ", ")); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Expected readiness: configured=%s, authorized=%s, usable=%s\n", report.ExpectedReadiness.Configured, report.ExpectedReadiness.Authorized, report.ExpectedReadiness.Usable); err != nil {
		return err
	}
	if err := renderReadinessConditions(cmd.OutOrStdout(), report.Conditions); err != nil {
		return err
	}
	if len(report.Blockers) == 0 {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Blockers: none"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Blockers:"); err != nil {
			return err
		}
		for _, blocker := range report.Blockers {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  - %s: %s; remediation: %s\n", blocker.Code, blocker.Detail, blocker.Remediation); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Disposition: %s\n", report.Disposition)
	return err
}

func newPackDeactivateCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface string
	var dryRun bool
	var resourceValues []string
	var jsonOutput, verbose bool
	var project bool
	var force bool
	cmd := &cobra.Command{Use: "deactivate <pack>", Short: "Deactivate a capability pack on one CLI surface", Args: func(cmd *cobra.Command, args []string) error {
		return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, project, "deactivate")
	}, RunE: func(cmd *cobra.Command, args []string) (runErr error) {
		defer func() {
			if runErr != nil {
				runErr = lifecycleCommandFailure(cmd, jsonOutput, project, "deactivate", runErr)
			}
		}()
		if project {
			if force {
				return usageErrorf("--force is accepted only for global deactivation")
			}
			if len(resourceValues) > 0 {
				return usageErrorf("--resource is not accepted with --project; personal project deactivation consumes exact receipts")
			}
			snapshot, err := workstationResolver.Resolve(workstation.Options{})
			if err != nil {
				return err
			}
			projectRoot, err := currentProjectRoot(snapshot)
			if err != nil {
				return err
			}
			adapter := projectRuntimeAdapter(cmd.Context(), opts, capabilitypack.Surface(surface), snapshot)
			preview, err := capabilitypack.PreviewProjectDeactivation(cmd.Context(), capabilitypack.ProjectDeactivationRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: adapter})
			if err != nil {
				return err
			}
			outputPreview := preview
			outputPreview.DryRun = dryRun
			defer func() { runErr = withPreview(runErr, outputPreview) }()
			if !jsonOutput {
				if err := renderProjectDeactivationPreview(cmd, preview, dryRun, verbose); err != nil {
					return err
				}
			}
			if preview.Disposition == capabilitypack.ProjectDeactivationBlocked {
				return failurecode.Error{Code: failurecode.PlanBlocked, Message: "personal project deactivation is blocked"}
			}
			if dryRun || preview.Disposition == capabilitypack.ProjectDeactivationConverged {
				return encodeJSONWhen(cmd, jsonOutput, outputPreview)
			}
			return approveAndApplyProjectDeactivation(cmd, opts, preview, adapter, jsonOutput, verbose)
		}
		resources := make([]capabilitypack.ResourceIdentity, 0, len(resourceValues))
		for _, value := range resourceValues {
			resource, err := capabilitypack.ParseResourceIdentity(value)
			if err != nil {
				return classify(err, failurecode.InvalidArguments)
			}
			resources = append(resources, resource)
		}
		facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
		if err != nil {
			return err
		}
		plan, err := facade.PreviewDeactivate(cmd.Context(), capabilitypack.DeactivationRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), Resources: resources, Force: force})
		if err != nil {
			return err
		}
		if err := renderActivationPlanOutput(cmd, plan, dryRun, jsonOutput, verbose); err != nil {
			return err
		}
		return applyPackPlan(cmd, opts, facade, plan, dryRun, jsonOutput, verbose)
	}}
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview the immutable plan without approval or mutation")
	cmd.Flags().StringArrayVar(&resourceValues, "resource", nil, "Remove one operational resource root (<kind>:<id>); repeatable")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit one stable versioned JSON report")
	cmd.Flags().BoolVar(&project, "project", false, "Remove personal activation consent for the current project")
	cmd.Flags().BoolVar(&force, "force", false, "Remove drifted paths proven to belong to this installed Pack receipt")
	cmd.Flags().BoolVar(&verbose, "verbose", false, verboseLifecycleUsage)
	_ = cmd.MarkFlagRequired("surface")
	addYesFlag(cmd)
	return cmd
}

func renderProjectDeactivationPreview(cmd *cobra.Command, preview capabilitypack.JSONProjectDeactivationPreview, dryRun, verbose bool) error {
	if !verbose && preview.Disposition == capabilitypack.ProjectDeactivationConverged {
		if preview.Runtime == capabilitypack.ProjectRuntimeNotRequired {
			return renderProjectRuntimeNotRequired(cmd, preview.Pack, preview.Surface)
		}
		return renderProjectNoChange(cmd, preview.Pack, preview.Surface, "inactive")
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\nProject root: %s\nPack: %s %s\nSurface: %s\nRuntime activation: %s\n", previewHeader("Personal project deactivation", dryRun), preview.ProjectRoot, preview.Pack.ID, preview.Pack.Version, preview.Surface, preview.Runtime); err != nil {
		return err
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Blockers: %s\nDisposition: %s\n", renderProjectInstallBlockers(preview.Blockers), preview.Disposition); err != nil {
		return err
	}
	return nil
}

func approveAndApplyProjectDeactivation(cmd *cobra.Command, opts Options, preview capabilitypack.JSONProjectDeactivationPreview, adapter capabilitypack.SurfaceAdapter, jsonOutput, verbose bool) error {
	approver := newApprover(cmd, opts.Terminal)
	if err := approver.ready(); err != nil {
		return err
	}
	if err := approveProjectDeactivation(approver, preview); err != nil {
		return err
	}
	result, err := capabilitypack.ApplyProjectDeactivation(cmd.Context(), capabilitypack.ProjectDeactivationApplyRequest{Preview: preview, Adapter: adapter, DestructiveCleanupApproved: true})
	if err != nil {
		return err
	}
	return renderProjectDeactivationResult(cmd, preview, result, jsonOutput, verbose)
}

func approveProjectDeactivation(approver approver, preview capabilitypack.JSONProjectDeactivationPreview) error {
	approved, err := approver.approve(fmt.Sprintf("Approve personal project deactivation for exact preview %s?", preview.Digest))
	if err != nil {
		return err
	}
	if !approved {
		return approvalDeclined("personal project deactivation was not approved")
	}
	return nil
}

func renderProjectDeactivationResult(cmd *cobra.Command, preview capabilitypack.JSONProjectDeactivationPreview, result capabilitypack.ProjectDeactivationApplyResult, jsonOutput, verbose bool) error {
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	}
	if !verbose {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Deactivated %s %s on %s in project: personal runtime deactivation verified\n", preview.Pack.ID, preview.Pack.Version, preview.Surface)
		return err
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), "Verified personal project deactivation")
	return err
}

func newPackUpdateCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface string
	var dryRun bool
	var aliasValues []string
	var resourceValues []string
	var allResources bool
	var jsonOutput, verbose bool
	var project bool
	var force bool
	cmd := &cobra.Command{
		Use: "update <pack>", Short: "Update an active capability pack to the catalog-current version", Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, project, "update")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if runErr != nil {
					runErr = lifecycleCommandFailure(cmd, jsonOutput, project, "update", runErr)
				}
			}()
			if !project && (len(resourceValues) > 0 || allResources) {
				return usageErrorf("--resource and --all-resources require --project; they change a project surface's resource selection")
			}
			if project {
				selection, err := projectUpdateSelection(resourceValues, allResources)
				if err != nil {
					return err
				}
				if surface == "" {
					return usageErrorf("--surface is required for project update")
				}
				if len(aliasValues) > 0 {
					return usageErrorf("--alias is not accepted for project update")
				}
				return runProjectPackUpdate(cmd, opts, workstationResolver, args[0], capabilitypack.Surface(surface), selection, force, dryRun, jsonOutput, verbose)
			}
			if surface == "" {
				return usageErrorf("--surface is required for global update")
			}
			aliases, err := parseSurfaceAliases(aliasValues)
			if err != nil {
				return err
			}
			facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			plan, err := facade.PreviewUpdate(cmd.Context(), capabilitypack.UpdateRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), Aliases: aliases, Force: force})
			if err != nil {
				return err
			}
			if err := renderActivationPlanOutput(cmd, plan, dryRun, jsonOutput, verbose); err != nil {
				return err
			}
			return applyPackPlan(cmd, opts, facade, plan, dryRun, jsonOutput, verbose)
		},
	}
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview the immutable plan without approval or mutation")
	cmd.Flags().StringArrayVar(&aliasValues, "alias", nil, "Set a surface-local alias (<kind>:<logical-id>=<host-name>); repeatable")
	cmd.Flags().StringArrayVar(&resourceValues, "resource", nil, "Replace the project selection with these operational resource roots (<kind>:<id>); repeatable")
	cmd.Flags().BoolVar(&allResources, "all-resources", false, "Select the whole Pack for the project surface, including resources later versions add")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit one stable versioned JSON report")
	cmd.Flags().BoolVar(&project, "project", false, "Update the shared project installation for one CLI surface")
	cmd.Flags().BoolVar(&force, "force", false, "Replace drifted paths proven to belong to this installed Pack receipt")
	cmd.Flags().BoolVar(&verbose, "verbose", false, verboseLifecycleUsage)
	addYesFlag(cmd)
	return cmd
}

func parseResourceSelection(values []string, client string) (capabilitypack.ResourceSelection, error) {
	selection := capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll, Client: client}
	if len(values) > 0 {
		selection.Mode = capabilitypack.SelectionCustom
	}
	for _, value := range values {
		resource, err := capabilitypack.ParseResourceIdentity(value)
		if err != nil {
			return capabilitypack.ResourceSelection{}, classify(err, failurecode.InvalidArguments)
		}
		selection.Roots = append(selection.Roots, resource)
	}
	return selection, nil
}

// projectUpdateSelection returns the replacement selection for a project
// update; nil keeps the installed selection.
func projectUpdateSelection(resourceValues []string, allResources bool) (*capabilitypack.ResourceSelection, error) {
	if allResources && len(resourceValues) > 0 {
		return nil, usageErrorf("--resource and --all-resources are mutually exclusive")
	}
	if !allResources && len(resourceValues) == 0 {
		return nil, nil
	}
	selection, err := parseResourceSelection(resourceValues, "")
	if err != nil {
		return nil, err
	}
	return &selection, nil
}

func runProjectPackUpdate(cmd *cobra.Command, opts Options, workstationResolver *workstation.Resolver, packID string, surface capabilitypack.Surface, selection *capabilitypack.ResourceSelection, force, dryRun, jsonOutput, verbose bool) (runErr error) {
	snapshot, err := workstationResolver.Resolve(workstation.Options{})
	if err != nil {
		return err
	}
	projectRoot, err := currentProjectRoot(snapshot)
	if err != nil {
		return err
	}
	if err := recoverProjectApply(cmd, snapshot, projectRoot, dryRun, jsonOutput); err != nil {
		return err
	}
	composition, err := resolvePackComposition(cmd.Context(), opts, workstationResolver)
	if err != nil {
		return err
	}
	facade := capabilitypack.NewFacade(composition.catalog, capabilitypack.WithClock(opts.Clock), capabilitypack.WithActivation(capabilitypack.NewFileActivationStore(composition.state.File()), nil), capabilitypack.WithExternalEffects(composition.tools, nil, nil))
	adapter := projectInstallAdapter(surface, composition.catalogRoot, composition.skills.Root(), composition.agents.RolesDir())
	report, err := facade.PreviewProjectUpdate(cmd.Context(), capabilitypack.ProjectUpdateRequest{PackID: packID, Surface: surface, ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Selection: selection, Force: force}, adapter)
	if err != nil {
		return err
	}
	outputReport := report
	outputReport.DryRun = dryRun
	defer func() { runErr = withPreview(runErr, outputReport) }()
	if !jsonOutput {
		if err := renderProjectInstallPreview(cmd, report, "Project update", dryRun, verbose); err != nil {
			return err
		}
	}
	if report.Disposition == capabilitypack.ProjectInstallBlocked {
		return capabilitypack.ProjectInstallNotActionableError{Disposition: report.Disposition}
	}
	if dryRun {
		return encodeJSONWhen(cmd, jsonOutput, outputReport)
	}
	if report.Disposition == capabilitypack.ProjectInstallConverged {
		return renderProjectNoOp(cmd, report, jsonOutput, verbose)
	}
	approver := newApprover(cmd, opts.Terminal)
	approved, err := approver.approve(fmt.Sprintf("Approve project update for exact preview %s?", report.Observation))
	if err != nil {
		return err
	}
	if !approved {
		return approvalDeclined("project update was not approved")
	}
	destructiveCleanupApproved := false
	if len(report.Retirements) > 0 {
		destructiveCleanupApproved, err = approver.approve(fmt.Sprintf("Approve destructive-cleanup phase for exact project update preview %s?", report.Observation))
		if err != nil {
			return err
		}
		if !destructiveCleanupApproved {
			return approvalDeclined("project update destructive-cleanup phase was not approved")
		}
	}
	result, err := facade.ApplyProjectInstall(cmd.Context(), capabilitypack.ProjectInstallApplyRequest{Preview: report, PackyHome: snapshot.PackyHome(), Adapter: adapter, DestructiveCleanupApproved: destructiveCleanupApproved})
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	}
	if !verbose {
		err = renderProjectInstallResultSummary(cmd, report, result, "Updated", false)
	} else {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "Verified project update")
	}
	if err != nil || opts.localCandidate != nil {
		return err
	}
	return offerProjectActivation(cmd, opts, facade, report, projectRoot, snapshot.PackyHome(), projectRuntimeAdapter(cmd.Context(), opts, surface, snapshot), verbose)
}

func applyPackPlan(cmd *cobra.Command, opts Options, facade capabilitypack.Facade, plan capabilitypack.ReconciliationPlan, dryRun, jsonOutput, verbose bool) error {
	if !plan.Applicable() {
		return lifecycleFailure(cmd, jsonOutput, "blocked", capabilitypack.PlanNotActionableError{Disposition: plan.Disposition()}, &plan)
	}
	if report, ok := plan.JSONNoOpReport(); ok && !dryRun {
		return encodeJSONWhen(cmd, jsonOutput, report)
	}
	if dryRun || plan.NoOp() {
		return encodeJSONWhen(cmd, jsonOutput, plan.JSONReport(dryRun))
	}
	approver := newApprover(cmd, opts.Terminal)
	if err := approver.ready(); err != nil {
		return lifecycleFailure(cmd, jsonOutput, "apply-noninteractive", err, &plan)
	}
	var receipts []capabilitypack.ApprovalReceipt
	for _, phase := range plan.Phases() {
		if !phase.ApprovalRequired {
			continue
		}
		approved, err := approver.approve(fmt.Sprintf("Approve %s phase for exact plan %s?", phase.Kind, plan.ID()))
		if err != nil {
			return lifecycleFailure(cmd, jsonOutput, "approval", err, &plan)
		}
		if !approved {
			operation := string(plan.Operation())
			if plan.Operation() == capabilitypack.OperationActivate {
				operation = "activation"
			}
			return lifecycleFailure(cmd, jsonOutput, "approval", approvalDeclined("%s cancelled; plan %s was not approved", operation, plan.ID()), &plan)
		}
		receipts = append(receipts, facade.Approve(plan, phase.Kind))
	}
	result, err := facade.Apply(cmd.Context(), capabilitypack.ApplyRequest{Plan: plan, Approvals: receipts})
	if err != nil {
		return lifecycleFailure(cmd, jsonOutput, "apply", err, &plan)
	}
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(capabilitypack.JSONApplyResultFor(plan, result))
	}
	if !verbose && result.Verified {
		return renderApplyResultSummary(cmd, plan, result)
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Verified plan %s: %d %s projections owned by %s\n", result.PlanID, result.Projections, surfaceName(plan.Surface()), plan.Pack().ID); err != nil {
		return err
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Apply result facts: verified=%s projections=%d\n", yesNo(result.Verified), result.Projections); err != nil {
		return err
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Readiness: configured=%s, authorized=%s, usable=%s\n", readinessValue(result.Readiness.Configured), readinessValue(result.Readiness.Authorized), readinessValue(result.Readiness.Usable)); err != nil {
		return err
	}
	if err := renderReadinessConditions(cmd.OutOrStdout(), result.Conditions); err != nil {
		return err
	}
	return writePendingHumanActions(cmd.OutOrStdout(), result.PendingHumanActions)
}

func newPackActivateCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface, client string
	var dryRun bool
	var project bool
	var aliasValues []string
	var resourceValues []string
	var jsonOutput, verbose bool
	cmd := &cobra.Command{
		Use: "activate <pack>", Short: "Activate a capability pack on one CLI surface", Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, project, "activate")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if runErr != nil {
					runErr = lifecycleCommandFailure(cmd, jsonOutput, project, "activate", runErr)
				}
			}()
			if project {
				if len(aliasValues) > 0 || len(resourceValues) > 0 || client != "" {
					return usageErrorf("--alias, --resource, and --client are not accepted with --project; project activation consumes the exact installed lock")
				}
				snapshot, err := workstationResolver.Resolve(workstation.Options{})
				if err != nil {
					return err
				}
				projectRoot, err := currentProjectRoot(snapshot)
				if err != nil {
					return err
				}
				repositories, err := registeredCatalogRepositories(snapshot, opts.Clock)
				if err != nil {
					return err
				}
				facade := capabilitypack.NewFacade(capabilitypack.Catalog{}, capabilitypack.WithClock(opts.Clock), capabilitypack.WithRegisteredCatalogs(repositories), capabilitypack.WithExternalEffects(projectExecutableResolver(opts, snapshot), nil, nil))
				store := capabilitypack.NewFileActivationStore(capabilitypack.NewStateLayout(snapshot.PackyHome()).File())
				global := capabilitypack.ObserveActiveIntents(cmd.Context(), store)
				globalRelevant := slices.Contains(global.FailedSurfaces, capabilitypack.Surface(surface))
				for _, intent := range global.Intents {
					globalRelevant = globalRelevant || intent.PackID == args[0] && intent.Surface == capabilitypack.Surface(surface)
				}
				if globalRelevant {
					facade, err = activationFacade(cmd.Context(), opts, workstationResolver)
					if err != nil {
						return err
					}
				}
				adapter := projectRuntimeAdapter(cmd.Context(), opts, capabilitypack.Surface(surface), snapshot)
				preview, err := facade.PreviewProjectActivation(cmd.Context(), capabilitypack.ProjectActivationRequest{
					PackID: args[0], Surface: capabilitypack.Surface(surface), ProjectRoot: projectRoot,
					PackyHome: snapshot.PackyHome(), Adapter: adapter,
				})
				if err != nil {
					return err
				}
				outputPreview := preview
				outputPreview.DryRun = dryRun
				defer func() { runErr = withPreview(runErr, outputPreview) }()
				if !jsonOutput {
					if err := renderProjectActivationPreview(cmd, preview, verbose); err != nil {
						return err
					}
				}
				if !preview.RuntimeRequired || dryRun || preview.Disposition == capabilitypack.ProjectActivationConverged || preview.Disposition == capabilitypack.ProjectActivationInheritedGlobal {
					return encodeJSONWhen(cmd, jsonOutput, outputPreview)
				}
				if err := newApprover(cmd, opts.Terminal).ready(); err != nil {
					return err
				}
				return approveAndApplyProjectActivation(cmd, opts, facade, preview, adapter, jsonOutput, verbose, "project activation cancelled")
			}
			aliases, err := parseSurfaceAliases(aliasValues)
			if err != nil {
				return err
			}
			selection, err := parseResourceSelection(resourceValues, client)
			if err != nil {
				return err
			}
			facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			plan, err := facade.Preview(cmd.Context(), capabilitypack.ActivationRequest{PackID: args[0], Surface: capabilitypack.Surface(surface), Aliases: aliases, Selection: selection})
			if err != nil {
				return err
			}
			if err := renderActivationPlanOutput(cmd, plan, dryRun, jsonOutput, verbose); err != nil {
				return err
			}
			return applyPackPlan(cmd, opts, facade, plan, dryRun, jsonOutput, verbose)
		},
	}
	cmd.Flags().StringVar(&client, "client", "", "Explicit custom-agent client (codex; global scope only)")
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview the immutable plan without approval or mutation")
	cmd.Flags().BoolVar(&project, "project", false, "Activate personal runtime effects from the current project installation")
	cmd.Flags().StringArrayVar(&aliasValues, "alias", nil, "Set a surface-local alias (<kind>:<logical-id>=<host-name>); repeatable")
	cmd.Flags().StringArrayVar(&resourceValues, "resource", nil, "Select one operational resource root (<kind>:<id>); repeatable")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit one stable versioned JSON report")
	cmd.Flags().BoolVar(&verbose, "verbose", false, verboseLifecycleUsage)
	_ = cmd.MarkFlagRequired("surface")
	addYesFlag(cmd)
	return cmd
}

func projectRuntimeAdapter(ctx context.Context, opts Options, surface capabilitypack.Surface, snapshot workstation.Snapshot) capabilitypack.SurfaceAdapter {
	if surface == "" {
		return projectOfflineAdapter(surface)
	}
	return discoveryAdapter(surface, nativeProjectRuntimeAdapter(ctx, opts, surface, snapshot), snapshot.Home(), "")
}

func nativeProjectRuntimeAdapter(ctx context.Context, opts Options, surface capabilitypack.Surface, snapshot workstation.Snapshot) capabilitypack.SurfaceAdapter {
	if adapter := opts.SurfaceAdapters[surface]; adapter != nil {
		return adapter
	}
	home := snapshot.Home()
	if surface == capabilitypack.SurfaceAgents && home != "" {
		layout := agents.NewCanonicalLayout(home)
		return withControlledCheckFacts(ctx, opts, surface, agents.NewSurfaceAdapter("", "", layout.RolesDir(), ""))
	}
	if surface == capabilitypack.SurfaceClaude && home != "" {
		executable, _ := opts.ClaudeLookPath("claude")
		layout := claudecode.NewCanonicalLayout(home)
		var adapter *claudecode.SurfaceAdapter
		if opts.ClaudeAuthorization != nil {
			adapter = claudecode.NewSurfaceAdapterWithAuthorization("", layout, snapshot.PackyHome(), executable, opts.ClaudeRunner, nil, opts.ClaudeAuthorization)
		} else {
			adapter = claudecode.NewSurfaceAdapter("", layout, snapshot.PackyHome(), executable, opts.ClaudeRunner, nil)
		}
		if opts.ClaudeRuntimeEvidence != nil {
			adapter = adapter.WithRuntimeEvidence(opts.ClaudeRuntimeEvidence)
		}
		return withControlledCheckFacts(ctx, opts, surface, adapter)
	}
	return withControlledCheckFacts(ctx, opts, surface, nativeProjectOfflineAdapter(surface))
}

func projectStatusAdapters(ctx context.Context, opts Options, snapshot workstation.Snapshot) map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceClaude: projectRuntimeAdapter(ctx, opts, capabilitypack.SurfaceClaude, snapshot),
		capabilitypack.SurfaceAgents: projectRuntimeAdapter(ctx, opts, capabilitypack.SurfaceAgents, snapshot),
	}
}

func projectExecutableResolver(opts Options, snapshot workstation.Snapshot) capabilitypack.ExecutableResolver {
	return toolbin.NewPATHResolver(opts.Runner.LookPath)
}

func projectStatusFacade(ctx context.Context, opts Options, snapshot workstation.Snapshot) (capabilitypack.Facade, error) {
	repositories, err := registeredCatalogRepositories(snapshot, opts.Clock)
	if err != nil {
		return capabilitypack.Facade{}, err
	}
	adapters := projectStatusAdapters(ctx, opts, snapshot)
	return capabilitypack.NewFacade(capabilitypack.Catalog{},
		capabilitypack.WithClock(opts.Clock),
		capabilitypack.WithRegisteredCatalogs(repositories),
		capabilitypack.WithActivation(capabilitypack.NewFileActivationStore(capabilitypack.NewStateLayout(snapshot.PackyHome()).File()), adapters),
		capabilitypack.WithExternalEffects(projectExecutableResolver(opts, snapshot), nil, nil),
		capabilitypack.WithControlledCheckEvidence(capabilitypack.NewFileControlledCheckStore(snapshot.PackyHome())),
	), nil
}

func hasProjectReceipt(workstationResolver *workstation.Resolver, entry capabilitypack.StatusEntry) bool {
	snapshot, err := workstationResolver.Resolve(workstation.Options{})
	if err != nil {
		return false
	}
	projectRoot, err := currentProjectRoot(snapshot)
	if err != nil {
		return false
	}
	installed, err := capabilitypack.ProjectHasReceipt(projectRoot, entry.Pack.ID, entry.Surface)
	return err == nil && installed
}

func currentProjectRoot(snapshot workstation.Snapshot) (string, error) {
	cwd, err := snapshot.CurrentDirectory()
	if err != nil {
		return "", failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("resolve current directory: %w", err))
	}
	return capabilitypack.DiscoverProjectRoot(cwd)
}

func registeredCatalogRepositories(snapshot workstation.Snapshot, clock func() time.Time) ([]string, error) {
	registrations, err := catalogstore.New(catalogstore.DefaultDataRoot(snapshot.Home()), nil, clock).Registrations()
	if err != nil {
		return nil, err
	}
	repositories := make([]string, 0, len(registrations))
	for _, registration := range registrations {
		repositories = append(repositories, registration.Repository.String())
	}
	return repositories, nil
}

func approveAndApplyProjectActivation(cmd *cobra.Command, opts Options, facade capabilitypack.Facade, preview capabilitypack.JSONProjectActivationPreview, adapter capabilitypack.SurfaceAdapter, jsonOutput, verbose bool, cancellation string) error {
	approver := newApprover(cmd, opts.Terminal)
	approvals := make([]capabilitypack.ProjectActivationApproval, 0, len(preview.Categories))
	for _, category := range preview.Categories {
		approved, err := approver.approve(fmt.Sprintf("Approve project %s for exact activation %s?", category.Kind, preview.Digest))
		if err != nil {
			return err
		}
		if !approved {
			return approvalDeclined("%s; %s was not approved", cancellation, category.Kind)
		}
		approvals = append(approvals, facade.ApproveProjectActivation(preview, category.Kind))
	}
	result, err := facade.ApplyProjectActivation(cmd.Context(), capabilitypack.ProjectActivationApplyRequest{Preview: preview, Approvals: approvals, Adapter: adapter})
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	}
	if !verbose {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Readiness: configured=%s, authorized=%s, usable=%s\nActivated %s %s on %s in project: personal runtime activation verified\n", result.Readiness.Configured, result.Readiness.Authorized, result.Readiness.Usable, preview.Pack.ID, preview.Pack.Version, preview.Surface)
		return err
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Verified personal project activation %s\nReadiness: configured=%s, authorized=%s, usable=%s\n", result.Digest, result.Readiness.Configured, result.Readiness.Authorized, result.Readiness.Usable); err != nil {
		return err
	}
	return renderReadinessConditions(cmd.OutOrStdout(), result.Conditions)
}

func renderProjectActivationPreview(cmd *cobra.Command, preview capabilitypack.JSONProjectActivationPreview, verbose bool) error {
	if !verbose {
		return renderProjectActivationSummary(cmd, preview)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Project activation preview\nProject root: %s\nPack: %s %s\nSurface: %s\nRuntime activation: %s\nSensitive lock identity: %s\n", preview.ProjectRoot, preview.Pack.ID, preview.Pack.Version, preview.Surface, preview.Disposition, preview.SensitiveLockIdentity); err != nil {
		return err
	}
	for _, category := range preview.Categories {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Approval category: %s (%d declared facts)\n", category.Kind, len(category.Details)); err != nil {
			return err
		}
		for _, detail := range category.Details {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  - %s: %s\n", detail.Resource, detail.Detail); err != nil {
				return err
			}
		}
	}
	if err := renderProjectRuntimeEffects(cmd.OutOrStdout(), preview.RuntimeEffects); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Expected readiness: configured=%s, authorized=%s, usable=%s\n", preview.ExpectedReadiness.Configured, preview.ExpectedReadiness.Authorized, preview.ExpectedReadiness.Usable); err != nil {
		return err
	}
	if err := renderReadinessConditions(cmd.OutOrStdout(), preview.Conditions); err != nil {
		return err
	}

	return nil
}

func lifecycleCommandFailure(cmd *cobra.Command, jsonOutput, project bool, operation string, err error) error {
	if project {
		return projectLifecycleFailure(cmd, jsonOutput, operation, "command", err)
	}
	return lifecycleFailure(cmd, jsonOutput, "preview", err, nil)
}

func lifecycleFailure(cmd *cobra.Command, jsonOutput bool, stage string, err error, plan *capabilitypack.ReconciliationPlan) error {
	if isReported(err) {
		return err
	}
	err = capabilitypack.ReportSafeError(err, plan)
	if jsonOutput {
		var approval *bool
		var actions *int
		if stage == "preview" || stage == "blocked" {
			no, zero := false, 0
			approval, actions = &no, &zero
		} else if stage == "approval" {
			yes, zero := true, 0
			approval, actions = &yes, &zero
		} else if stage == "apply-noninteractive" {
			no := false
			approval = &no
		} else if stage == "apply" {
			yes := true
			approval = &yes
		}
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		_ = json.NewEncoder(cmd.OutOrStdout()).Encode(capabilitypack.JSONFailureFor(stage, err, plan, dryRun, approval, actions))
	}
	return reportedWhen(jsonOutput, err)
}

func projectLifecycleFailure(cmd *cobra.Command, jsonOutput bool, operation, stage string, err error) error {
	if isReported(err) {
		return err
	}
	public := []string{capabilitypack.CatalogAdoptionGuide}
	var unregistered capabilitypack.UnregisteredCatalogError
	if errors.As(err, &unregistered) {
		public = append(public, unregistered.Repository)
	}
	var previewed previewedError
	var preview any
	if errors.As(err, &previewed) {
		preview = previewed.preview
	}
	err = reportredaction.ErrorKeeping(err, public, nil, projectAliasValues(cmd))
	if jsonOutput {
		report := capabilitypack.JSONProjectFailureFor(operation, stage, err)
		report.Preview = preview
		_ = json.NewEncoder(cmd.OutOrStdout()).Encode(report)
	}
	return reportedWhen(jsonOutput, err)
}

// previewedError carries the preview a failed project lifecycle command
// computed, so its Failure Report can embed the blockers and remediation.
type previewedError struct {
	error
	preview any
}

func (e previewedError) Unwrap() error { return e.error }

// withPreview attaches preview to err unless err already carries one.
func withPreview(err error, preview any) error {
	var previewed previewedError
	if err == nil || errors.As(err, &previewed) {
		return err
	}
	return previewedError{error: err, preview: preview}
}

// encodeJSONWhen writes report as the command's one JSON document under --json.
func encodeJSONWhen(cmd *cobra.Command, jsonOutput bool, report any) error {
	if !jsonOutput {
		return nil
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
}

func projectLifecycleArgs(cmd *cobra.Command, args []string, validate cobra.PositionalArgs, jsonOutput, project bool, operation string) error {
	err := classify(validate(cmd, args), failurecode.UsageError)
	if verbose, _ := cmd.Flags().GetBool("verbose"); err == nil && verbose {
		if jsonOutput {
			err = usageErrorf(verboseWithJSON)
		} else if operation == "status" && len(args) == 0 && !project {
			err = usageErrorf("--verbose is valid only for status of one pack or with --project")
		}
	}
	if err == nil {
		if flag := cmd.Flags().Lookup("surface"); flag != nil && flag.Changed && flag.Value.String() != "" {
			err = capabilitypack.ValidateSurface(capabilitypack.Surface(flag.Value.String()))
		}
	}
	if err == nil || failurecode.Of(err) == failurecode.UsageError || !project && (operation == "status" || operation == "check") {
		return err
	}
	return lifecycleCommandFailure(cmd, jsonOutput, project, operation, err)
}

// projectAliasValues returns the --alias values a failure report redacts.
func projectAliasValues(cmd *cobra.Command) []string {
	if flag := cmd.Flags().Lookup("alias"); flag == nil || !flag.Changed {
		return nil
	}
	values, _ := cmd.Flags().GetStringArray("alias")
	return values
}

func surfaceName(surface capabilitypack.Surface) string {
	if surface == capabilitypack.SurfaceClaude {
		return "Claude Code"
	}
	return "Agents"
}

func parseSurfaceAliases(values []string) ([]capabilitypack.SurfaceAlias, error) {
	if values == nil {
		return nil, nil
	}
	aliases := make([]capabilitypack.SurfaceAlias, 0, len(values))
	for _, value := range values {
		if strings.Count(value, "=") != 1 {
			return nil, failurecode.Error{Code: failurecode.InvalidArguments, Message: fmt.Sprintf("invalid --alias %q: expected <kind>:<logical-id>=<host-name>", value)}
		}
		identity, name, _ := strings.Cut(value, "=")
		kind, id, ok := strings.Cut(identity, ":")
		if !ok || kind == "" || id == "" || name == "" {
			return nil, failurecode.Error{Code: failurecode.InvalidArguments, Message: fmt.Sprintf("invalid --alias %q: expected <kind>:<logical-id>=<host-name>", value)}
		}
		aliases = append(aliases, capabilitypack.SurfaceAlias{Kind: kind, ID: id, Name: name})
	}
	return aliases, nil
}

func readinessValue(value capabilitypack.ReadinessValue) string {
	return string(value)
}

func activationFacade(ctx context.Context, opts Options, workstationResolver *workstation.Resolver) (capabilitypack.Facade, error) {
	composition, err := resolvePackComposition(ctx, opts, workstationResolver)
	if err != nil {
		return capabilitypack.Facade{}, err
	}
	agentsAdapter := agents.NewSurfaceAdapter(composition.catalogRoot, composition.skills.Root(), composition.agents.RolesDir(), filepath.Dir(composition.state.File()))

	store := capabilitypack.NewFileActivationStore(composition.state.File())
	claudeLayout := composition.claude
	claudeExecutable, _ := opts.ClaudeLookPath("claude")
	ownership := claudecode.NewCapabilityPackOwnershipProvider(store, composition.catalog.IntentPackResolver(), claudeLayout, composition.catalogRoot)
	var claudeAdapter *claudecode.SurfaceAdapter
	if opts.ClaudeAuthorization != nil {
		claudeAdapter = claudecode.NewSurfaceAdapterWithAuthorization(composition.catalogRoot, claudeLayout, filepath.Dir(composition.state.File()), claudeExecutable, opts.ClaudeRunner, ownership, opts.ClaudeAuthorization)
	} else {
		claudeAdapter = claudecode.NewSurfaceAdapter(composition.catalogRoot, claudeLayout, filepath.Dir(composition.state.File()), claudeExecutable, opts.ClaudeRunner, ownership)
	}
	if opts.ClaudeRuntimeEvidence != nil {
		claudeAdapter = claudeAdapter.WithRuntimeEvidence(opts.ClaudeRuntimeEvidence)
	}
	cwd, err := opts.Getwd()
	if err != nil {
		return capabilitypack.Facade{}, err
	}
	adapters := opts.SurfaceAdapters
	if adapters == nil {
		adapters = map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
			capabilitypack.SurfaceAgents: withControlledCheckFacts(ctx, opts, capabilitypack.SurfaceAgents, discoveryAdapter(capabilitypack.SurfaceAgents, agentsAdapter, composition.claude.Home, cwd)),

			capabilitypack.SurfaceClaude: withControlledCheckFacts(ctx, opts, capabilitypack.SurfaceClaude, discoveryAdapter(capabilitypack.SurfaceClaude, claudeAdapter, composition.claude.Home, cwd)),
		}
	}
	acquirers := externalToolAcquirers(composition.engram)
	var executor capabilitypack.ExternalExecutor = runnerExternalExecutor{runner: opts.Runner}
	if opts.localCandidate != nil {
		acquirers = nil
		executor = nil
	}
	return capabilitypack.NewFacade(composition.catalog,
		capabilitypack.WithClock(opts.Clock),
		capabilitypack.WithActivation(store, adapters),
		capabilitypack.WithControlledCheckEvidence(capabilitypack.NewFileControlledCheckStore(filepath.Dir(composition.state.File()))),
		capabilitypack.WithExternalEffects(
			composition.tools,
			acquirers,
			executor,
		),
	), nil
}

func withControlledCheckFacts(ctx context.Context, opts Options, surface capabilitypack.Surface, adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
	if surface == capabilitypack.SurfaceAgents {
		return capabilitypack.WithControlledCheckDescriptor(adapter, func() capabilitypack.ControlledCheckDescriptor {
			return capabilitypack.ControlledCheckDescriptor{
				AdapterVersion: "packy/" + packyversion.Value + "/agents-surface/v1",
				HostVersion:    "unobservable",
				Instructions:   []string{"In your explicitly selected client, exercise the selected Pack behavior. Projected content alone does not establish authorization or runtime usability."},
			}
		})
	}
	return capabilitypack.WithControlledCheckDescriptor(adapter, sync.OnceValue(func() capabilitypack.ControlledCheckDescriptor {
		return capabilitypack.ControlledCheckDescriptor{
			AdapterVersion: "packy/" + packyversion.Value + "/" + string(surface) + "-surface/v1",
			HostVersion:    observableSurfaceVersion(ctx, opts.Runner, string(surface)),
			Instructions:   []string{fmt.Sprintf("In a fresh %s session, exercise the selected Pack behavior and record whether it succeeds.", surface)},
		}
	}))
}

func observableSurfaceVersion(ctx context.Context, runner Runner, command string) string {
	path, err := runner.LookPath(command)
	if err != nil {
		return "unobservable"
	}
	output, ok := runner.(outputRunner)
	if !ok {
		return "unobservable"
	}
	stdout, stderr, exitCode, err := output.RunOutput(ctx, path, "--version")
	if err != nil || exitCode != 0 {
		return "unobservable"
	}
	outputText := strings.TrimSpace(stdout)
	if outputText == "" {
		outputText = strings.TrimSpace(stderr)
	}
	if index := strings.IndexByte(outputText, '\n'); index >= 0 {
		outputText = outputText[:index]
	}
	version := observableVersionPattern.FindString(outputText)
	if version == "" {
		return "unobservable"
	}
	return command + "/" + version
}

var observableVersionPattern = regexp.MustCompile(`\bv?[0-9]+(?:\.[0-9]+)+(?:[-+][0-9A-Za-z.-]+)?\b`)

type outputRunner interface {
	RunOutput(context.Context, string, ...string) (string, string, int, error)
}

type claudeRunner struct{ runner Runner }

func (r claudeRunner) Run(ctx context.Context, command claudecode.Command) claudecode.Result {
	if runner, ok := r.runner.(outputRunner); ok {
		stdout, stderr, exitCode, err := runner.RunOutput(ctx, command.Executable, command.Args...)
		return claudecode.Result{Stdout: stdout, Stderr: stderr, ExitCode: exitCode, Err: err}
	}
	err := r.runner.Run(ctx, command.Executable, command.Args...)
	return claudecode.Result{Err: err}
}

func renderActivationPlanVerbose(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, dryRun bool) error {
	words := globalLifecycleWords[plan.Operation()]
	prefix := words.plan + " plan"
	if dryRun {
		prefix = words.plan + " dry-run plan"
	}
	packLabel := plan.Pack().ID
	if plan.Operation() != capabilitypack.OperationUpdate && plan.Operation() != capabilitypack.OperationDeactivate {
		packLabel += " " + plan.Pack().Version
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s\nDigest: %s\nPack: %s\nSurface: %s\n", prefix, plan.ID(), plan.Digest(), packLabel, plan.Surface()); err != nil {
		return err
	}
	if plan.Operation() == capabilitypack.OperationUpdate {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Version: %s -> %s (catalog-current)\nIntent revision: %d\n", plan.OldVersion(), plan.Pack().Version, plan.IntentRevision()); err != nil {
			return err
		}
	} else if plan.Operation() == capabilitypack.OperationDeactivate {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Active version: %s\nIntent revision: %d\n", plan.OldVersion(), plan.IntentRevision()); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Version: %s\nIntent revision: %d\n", plan.Pack().Version, plan.IntentRevision()); err != nil {
		return err
	}
	if err := writeCatalogDisclosure(cmd.OutOrStdout(), plan.Catalog()); err != nil {
		return err
	}
	selection := plan.Selection()
	if selection.Client != "" {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Custom-agent client: %s · scope: global\n", selection.Client); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Selection mode: %s\n", selection.Mode); err != nil {
		return err
	}
	for _, root := range selection.Roots {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Selection root: %s\n", root); err != nil {
			return err
		}
	}
	for _, activation := range plan.Activations() {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Activation: %s %s %s\n", activation.Role, activation.Pack.ID, activation.Pack.Version); err != nil {
			return err
		}
	}
	for _, alias := range plan.Aliases() {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Alias: %s:%s=%s\n", alias.Kind, alias.ID, alias.Name); err != nil {
			return err
		}
	}
	if err := writeAuthorityOrigins(cmd.OutOrStdout(), plan.JSONReport(dryRun).SensitiveEffects); err != nil {
		return err
	}
	if err := renderPackContract(cmd, plan.LifecycleContract()); err != nil {
		return err
	}
	for _, resource := range plan.JSONReport(dryRun).ResourceGraph.Resources {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resource graph: resource=%s role=%s dependency_chain=%s requires=%s notices=%s\n",
			resource.Resource, resource.Role, renderIdentityChain(resource.DependencyChain),
			renderIdentityChain(resource.Requires), renderIdentityChain(resource.Notices)); err != nil {
			return err
		}
	}
	if err := renderRuntimeModes(cmd, plan.RuntimeModeResults()); err != nil {
		return err
	}
	readiness := plan.Readiness()
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Expected readiness: configured=%s, authorized=%s, usable=%s\nObserved evidence: %s\nPending evidence: %s\n", readinessValue(readiness.Configured), readinessValue(readiness.Authorized), readinessValue(readiness.Usable), renderPendingAction(plan.Evidence()), renderPendingAction(plan.PendingEvidence())); err != nil {
		return err
	}
	if err := renderReadinessConditions(cmd.OutOrStdout(), plan.Conditions()); err != nil {
		return err
	}
	structured := plan.JSONReport(dryRun)
	if structured.ContractDiff.BaselineAvailable {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Contract diff baseline: available"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Contract diff baseline: unavailable (%s)\nPrior resource contract is unavailable; empty categories do not mean no changes.\n", structured.ContractDiff.UnavailableReason); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Contract diff: added=%s changed=%s removed=%s retained=%s\n", joinFacts(structured.ContractDiff.Added), joinFacts(structured.ContractDiff.Changed), joinFacts(structured.ContractDiff.Removed), joinFacts(structured.ContractDiff.Retained)); err != nil {
		return err
	}
	disposition := plan.Disposition()
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Plan disposition: %s\n", disposition); err != nil {
		return err
	}
	if disposition == capabilitypack.PlanBlocked || disposition == capabilitypack.PlanMixed {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Cannot apply %s: %d blockers\nPreserved or blocked projections:\n", strings.ToLower(words.plan), len(plan.Blockers())); err != nil {
			return err
		}
		if err := writePlanBlockers(cmd.OutOrStdout(), plan.Blockers()); err != nil {
			return err
		}
		if disposition == capabilitypack.PlanBlocked {
			return nil
		}
	}
	if disposition == capabilitypack.PlanMixed {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Applicable actions (not applied while required blockers remain):"); err != nil {
			return err
		}
	}
	if plan.NoOp() {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "Already converged: no approval or Apply required.")
		return err
	}
	for _, resolution := range plan.Resolutions() {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Requirement: %s available=%s path=%s origin=%s acquisition_source=%s acquisition_version=%s\n",
			resolution.Tool, yesNo(resolution.Available), resolution.Path, resolution.Origin,
			factOrNone(resolution.AcquisitionSource), factOrNone(resolution.AcquisitionVersion)); err != nil {
			return err
		}
	}
	for _, phase := range structured.Phases {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Phase: %s (%s)\n", phase.Kind, phase.Digest); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Phase approval required: %s\n", yesNo(phase.ApprovalRequired)); err != nil {
			return err
		}
		for _, action := range phase.Actions {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  - %s\n", action.Description); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(),
				"    Action facts: id=%s kind=%s consent=%s source=%s target=%s command=%s args=%s version=%s consequences=%s rollback_limits=%s mode=%s adapter_provenance=%s\n",
				action.ID, factOrNone(string(action.Kind)), factOrNone(string(action.Consent)), factOrNone(action.Source),
				factOrNone(action.Target), factOrNone(action.Command), joinFacts(action.Args), factOrNone(action.Version),
				factOrNone(action.Consequences), factOrNone(action.RollbackLimits), factOrNone(string(action.Mode)),
				factOrNone(action.AdapterProvenance),
			); err != nil {
				return err
			}
		}
	}
	return writePendingHumanActions(cmd.OutOrStdout(), plan.PendingHumanActions())
}

// renderActivationPlanOutput prints the human plan. Under --json it prints
// nothing: applyPackPlan or the Failure Report writes the one JSON document.
func renderActivationPlanOutput(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, dryRun, jsonOutput, verbose bool) error {
	if jsonOutput {
		return nil
	}
	if verbose {
		return renderActivationPlanVerbose(cmd, plan, dryRun)
	}
	return renderActivationPlanSummary(cmd, plan, dryRun)
}

func renderPackContract(cmd *cobra.Command, contract capabilitypack.LifecycleContract) error {
	return renderPackShowContract(cmd.OutOrStdout(), contract)
}

func joinFacts(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func factOrNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

type runnerExternalExecutor struct{ runner Runner }

func (e runnerExternalExecutor) Execute(ctx context.Context, action capabilitypack.ProjectionAction) error {
	return e.runner.Run(ctx, action.Command, action.Args...)
}

func newControlledCheckCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface, result, client string
	var project, dryRun, jsonOutput bool
	var resourceValues []string
	cmd := &cobra.Command{
		Use:   "check <pack>",
		Short: "Record a controlled runtime check separately from Pack activation",
		Long: `Preview the exact controlled runtime check of an installed Pack closure, or
record the result a person observed after performing its instructions.

The Pack must be active on the surface, or installed on it in the current
project with --project. Otherwise check fails with not_installed before the
preview and names the activate or install command. A --resource must belong
to the active selection; the check always covers the whole active closure.

Recording with --result needs an interactive terminal and explicit approval.
Without one, check fails before the preview; --dry-run shows it. --yes is
not accepted: the evidence is a human observation, kept only in this
workstation's Packy Home. Automation can read it with status --require usable
but cannot record it.

With --json, stdout holds one controlled-check-preview report for --dry-run, or
one controlled-check-record report after recording. The human preview and the
approval prompt then go to stderr.`,
		Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.ExactArgs(1), jsonOutput, project, "check")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if project && jsonOutput && runErr != nil {
					runErr = projectLifecycleFailure(cmd, jsonOutput, "check", "command", runErr)
				}
			}()
			if len(resourceValues) > 0 && project {
				return usageErrorf("--resource is not supported with --project; the installed project closure is checked exactly")
			}
			selection, err := parseResourceSelection(resourceValues, client)
			if err != nil {
				return err
			}
			if !dryRun && result != "positive" && result != "negative" {
				return usageErrorf("--result must be positive or negative when recording a controlled runtime check")
			}
			if !dryRun && !opts.Terminal.Interactive(cmd.InOrStdin()) {
				return errControlledCheckInteractiveRequired
			}
			snapshot, err := workstationResolver.Resolve(workstation.Options{})
			if err != nil {
				return err
			}
			projectRoot := ""
			adapter := capabilitypack.SurfaceAdapter(nil)
			if project {
				projectRoot, err = currentProjectRoot(snapshot)
				if err != nil {
					return err
				}
				adapter = projectRuntimeAdapter(cmd.Context(), opts, capabilitypack.Surface(surface), snapshot)
			}
			facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			preview, err := facade.PreviewControlledCheck(cmd.Context(), capabilitypack.ControlledCheckRequest{
				PackID: args[0], Surface: capabilitypack.Surface(surface), ProjectRoot: projectRoot,
				PackyHome: snapshot.PackyHome(), Selection: selection, Adapter: adapter,
			})
			if err != nil {
				return err
			}
			if dryRun && jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(preview)
			}
			human := cmd.OutOrStdout()
			if jsonOutput {
				human = cmd.ErrOrStderr()
			}
			if err := renderControlledCheckPreview(human, preview, dryRun); err != nil {
				return err
			}
			if dryRun {
				return nil
			}
			prompt := fmt.Sprintf("Record a %s controlled runtime result for exact identity %s?", result, preview.ValidityIdentity)
			approved, err := opts.Terminal.Approve(cmd.InOrStdin(), human, prompt)
			if err != nil {
				return err
			}
			if !approved {
				return approvalDeclined("controlled runtime check result was not approved")
			}
			value := capabilitypack.ReadinessTrue
			if result == "negative" {
				value = capabilitypack.ReadinessFalse
			}
			evidence, err := facade.RecordControlledCheck(cmd.Context(), preview, value)
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(capabilitypack.ControlledCheckRecordFor(preview, evidence))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Recorded %s controlled runtime evidence at %s\n", result, evidence.ObservedAt)
			return err
		},
	}
	cmd.Flags().StringVar(&client, "client", "", "Explicit custom-agent client (codex; global scope only)")
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().StringVar(&result, "result", "", "Observed result to record (positive or negative)")
	cmd.Flags().BoolVar(&project, "project", false, "Check the current project's installed Pack closure")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview the exact controlled check without recording evidence")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit versioned JSON: a controlled-check-preview with --dry-run, or a controlled-check-record after recording")
	cmd.Flags().StringArrayVar(&resourceValues, "resource", nil, "Require a resource of the active selection (<kind>:<id>); repeatable")
	_ = cmd.MarkFlagRequired("surface")
	return cmd
}

func renderControlledCheckPreview(w io.Writer, preview capabilitypack.ControlledCheckPreview, dryRun bool) error {
	if _, err := fmt.Fprintf(w, "%s\nPack: %s %s\nSurface: %s\nScope: %s\nSelected resource closure: %s\nProjection revision: %s\nAdapter version: %s\nObservable host version: %s\nValidity identity: %s\nExisting evidence: %s\n", previewHeader("Controlled runtime check", dryRun), preview.Pack, preview.PackVersion, preview.Surface, preview.Scope, renderIdentityChain(preview.Resources), preview.ProjectionRevision, preview.AdapterVersion, preview.HostVersion, preview.ValidityIdentity, preview.CurrentEvidence.State); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w, "Check instructions:"); err != nil {
		return err
	}
	for _, instruction := range preview.Instructions {
		if _, err := fmt.Fprintf(w, "  - %s\n", instruction); err != nil {
			return err
		}
	}
	return nil
}

func newPackStatusCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var surface string
	var resource string
	var require string
	var jsonOutput, verbose bool
	var project bool
	cmd := &cobra.Command{
		Use: "status [pack]", Short: "Inspect capability pack status",
		Long: `Inspect capability pack status.

--require usable is a gate automation can read. It passes only when every
projection is configured and a person has recorded a current positive packy
check for the same installation on this workstation. That check proves the
host ran the Pack, so when the host does not expose authorization, status
reports it as authorized (authorization-inferred). An authorization denial the
host reports still fails the gate.`,
		Args: func(cmd *cobra.Command, args []string) error {
			return projectLifecycleArgs(cmd, args, cobra.MaximumNArgs(1), jsonOutput, project, "status")
		},
		RunE: func(cmd *cobra.Command, args []string) (runErr error) {
			defer func() {
				if project && runErr != nil {
					runErr = projectLifecycleFailure(cmd, jsonOutput, "status", "command", runErr)
				}
			}()
			packID := ""
			if len(args) == 1 {
				packID = args[0]
			}
			if project {
				if resource != "" {
					return usageErrorf("--resource is not yet supported with --project")
				}
				if require != "" && require != "installed" && require != "usable" {
					return usageErrorf("--require with --project accepts installed or usable")
				}
				if require == "usable" && (packID == "" || surface == "") {
					return usageErrorf("--require usable with --project requires one pack and --surface")
				}
				snapshot, err := workstationResolver.Resolve(workstation.Options{})
				if err != nil {
					return err
				}
				projectRoot, err := currentProjectRoot(snapshot)
				if err != nil {
					return err
				}
				statusRequest := capabilitypack.ProjectStatusRequest{
					ProjectRoot: projectRoot, PackID: packID, Surface: capabilitypack.Surface(surface), RequireInstalled: require == "installed", RequireUsable: require == "usable", PackyHome: snapshot.PackyHome(),
					Adapters: projectStatusAdapters(cmd.Context(), opts, snapshot), Resolver: projectExecutableResolver(opts, snapshot),
				}
				facade, err := projectStatusFacade(cmd.Context(), opts, snapshot)
				if err != nil {
					return err
				}
				store := capabilitypack.NewFileActivationStore(capabilitypack.NewStateLayout(snapshot.PackyHome()).File())
				global := capabilitypack.ObserveActiveIntents(cmd.Context(), store)
				globalRelevant := packID == "" && (len(global.FailedSurfaces) > 0 || len(global.Intents) > 0)
				for _, failed := range global.FailedSurfaces {
					globalRelevant = globalRelevant || surface == "" || failed == capabilitypack.Surface(surface)
				}
				for _, intent := range global.Intents {
					globalRelevant = globalRelevant || intent.PackID == packID && (surface == "" || intent.Surface == capabilitypack.Surface(surface))
				}
				if globalRelevant {
					fullFacade, facadeErr := activationFacade(cmd.Context(), opts, workstationResolver)
					if facadeErr != nil {
						return facadeErr
					}
					facade = fullFacade
				}
				report, err := facade.InspectProjectStatus(cmd.Context(), statusRequest)
				var interrupted capabilitypack.ProjectApplyInterruptedError
				if !jsonOutput && errors.As(err, &interrupted) {
					if _, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Installation: interrupted\nFailure: %s\nInterrupted: %s of %s\nRemediation: %s\nJournal: %s\n", failurecode.ProjectApplyInterrupted, interrupted.Operation, interrupted.PackID, capabilitypack.ProjectApplyInterruptedRemediation, interrupted.Journal); writeErr != nil {
						return writeErr
					}
					return reported(err)
				}
				if err != nil {
					return err
				}
				requirementErr := projectRequirementError(report, require)
				if jsonOutput {
					if requirementErr != nil {
						report.Error = failureObject(requirementErr)
					}
					if err := json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
						return err
					}
				} else if verbose {
					if err := renderProjectStatus(cmd, report); err != nil {
						return err
					}
				} else if err := renderProjectStatusSummary(cmd, report); err != nil {
					return err
				}
				return reportedWhen(jsonOutput, requirementErr)
			}
			if require != "" && (require != "usable" || packID == "" || surface == "") {
				return usageErrorf("--require usable is valid only for status of one pack and surface")
			}
			if resource != "" && (packID == "" || surface == "") {
				return usageErrorf("--resource is valid only for status of one pack and surface")
			}
			facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			report, err := facade.Status(cmd.Context(), capabilitypack.StatusRequest{
				PackID: packID, Surface: capabilitypack.Surface(surface),
				Resource: resource, RequireUsable: require == "usable",
			})
			if err != nil {
				return err
			}
			var requirementErr error
			if report.Requirement != nil && !report.Requirement.Satisfied {
				message := fmt.Sprintf("pack %q on %s is not freshly observed usable", packID, surface)
				if report.Requirement.Resource.Kind != "" {
					message = fmt.Sprintf("resource %q in pack %q on %s is not freshly observed usable", report.Requirement.Resource, packID, surface)
				}
				requirementErr = failurecode.Error{Code: failurecode.RequirementUnmet, Message: message}
			}
			if jsonOutput {
				var document any = report.JSONOverviewReport()
				if packID != "" && surface != "" {
					targeted := report.JSONTargetedReport()
					if requirementErr != nil {
						targeted.Error = failureObject(requirementErr)
					}
					document = targeted
				}
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(document); err != nil {
					return err
				}
			} else if packID == "" {
				return renderPackStatusOverview(cmd, report, currentProjectStatuses(cmd, opts, workstationResolver, facade, capabilitypack.Surface(surface)))
			} else if surface == "" && (!verbose || len(report.Entries) == 0) {
				project := slices.DeleteFunc(currentProjectStatuses(cmd, opts, workstationResolver, facade, ""), func(status capabilitypack.JSONProjectPackStatus) bool {
					return status.Pack.ID != packID
				})
				if len(report.Entries) == 0 && len(project) == 0 {
					_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s is not installed or active on any surface\n", packID)
					return err
				}
				return renderPackStatusOverview(cmd, report, project)
			} else {
				render := renderPackStatusSummary
				if verbose {
					render = renderPackStatusVerbose
				}
				for _, entry := range report.Entries {
					if err := render(cmd, entry, report.Focused, hasProjectReceipt(workstationResolver, entry)); err != nil {
						return err
					}
				}
			}
			return reportedWhen(jsonOutput, requirementErr)
		},
	}
	cmd.Flags().StringVar(&surface, "surface", "", "CLI surface (claude or agents)")
	cmd.Flags().StringVar(&resource, "resource", "", "Inspect one selected resource (<kind>:<id>)")
	cmd.Flags().StringVar(&require, "require", "", "Require a readiness dimension (usable)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	cmd.Flags().BoolVar(&project, "project", false, "Inspect the shared project installation and personal runtime axes")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "Print the complete status evidence instead of the Lifecycle summary")
	return cmd
}

// projectRequirementError reports the first Pack of report that fails the
// --require dimension, or nil when require is empty or met.
func projectRequirementError(report capabilitypack.JSONProjectStatusReport, require string) error {
	if require == "" {
		return nil
	}
	for _, status := range report.Packs {
		if !status.RequirementSatisfied {
			return failurecode.Error{Code: failurecode.RequirementUnmet, Message: fmt.Sprintf("pack %q on %s is not %s", status.Pack.ID, status.Surface, require)}
		}
	}
	if len(report.Packs) == 0 {
		return failurecode.Error{Code: failurecode.RequirementUnmet, Message: fmt.Sprintf("project has no %s capability packs", require)}
	}
	return nil
}

func newProjectVerifyCommand(getwd func() (string, error), clock func() time.Time) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify the current project's committed Pack contract",
		Long:  "Verify packy.json, packy.lock.json, required notices, and every locked project projection without reading or changing personal runtime state.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := getwd()
			if err != nil {
				return failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("resolve current directory: %w", err))
			}
			projectRoot, err := capabilitypack.DiscoverProjectRoot(cwd)
			if err != nil {
				return err
			}
			report := capabilitypack.VerifyProject(cmd.Context(), projectRoot, map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
				capabilitypack.SurfaceClaude: projectOfflineAdapter(capabilitypack.SurfaceClaude),
				capabilitypack.SurfaceAgents: projectOfflineAdapter(capabilitypack.SurfaceAgents),
			}, clock())
			if jsonOutput {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
					return err
				}
			} else if err := renderProjectVerification(cmd, report); err != nil {
				return err
			}
			if report.Error != nil {
				return reportedWhen(jsonOutput, *report.Error)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	return cmd
}

func renderProjectVerification(cmd *cobra.Command, report capabilitypack.ProjectVerificationReport) error {
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Project Pack verification: %s\nPacks: %d; surfaces: %d; projections: %d/%d verified; findings: %d\n", report.Result, report.Summary.Packs, report.Summary.Surfaces, report.Summary.Verified, report.Summary.Projections, report.Summary.Findings); err != nil {
		return err
	}
	for _, finding := range report.Findings {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Finding: %s: %s\nRemediation: %s\n", finding.Code, finding.Detail, finding.Remediation); err != nil {
			return err
		}
	}
	for _, entry := range report.Entries {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s on %s: %s; projections=%d/%d verified\n", entry.Pack.ID, entry.Pack.Version, entry.Surface, entry.Installation, entry.Verified, entry.Projections); err != nil {
			return err
		}
		for _, finding := range entry.Findings {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Finding: %s: %s\n  Remediation: %s\n", finding.Code, finding.Detail, finding.Remediation); err != nil {
				return err
			}
		}
	}
	return nil
}

// recoverProjectApply recovers an interrupted project Apply before a
// project-mutating command previews, and prints its summary line to stderr
// under --json so stdout keeps only the report. A dry run changes nothing, so
// it fails with the interruption instead.
func recoverProjectApply(cmd *cobra.Command, snapshot workstation.Snapshot, projectRoot string, dryRun, jsonOutput bool) error {
	if dryRun {
		return capabilitypack.CheckInterruptedProjectApply(snapshot.PackyHome(), projectRoot)
	}
	recovery, err := capabilitypack.RecoverProjectApply(cmd.Context(), capabilitypack.ProjectRecoveryRequest{ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(), Adapter: projectOfflineAdapter("")})
	if err != nil || recovery.Operation == "" {
		return err
	}
	out := cmd.OutOrStdout()
	if jsonOutput {
		out = cmd.ErrOrStderr()
	}
	_, err = fmt.Fprintln(out, projectRecoverySummary(recovery))
	return err
}

func projectOfflineAdapter(surface capabilitypack.Surface) capabilitypack.SurfaceAdapter {
	if surface != "" {
		return discoveryAdapter(surface, nativeProjectOfflineAdapter(surface), "", "")
	}
	return capabilitypack.NewProjectSurfaceAdapterSet(map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: projectOfflineAdapter(capabilitypack.SurfaceAgents),
		capabilitypack.SurfaceClaude: projectOfflineAdapter(capabilitypack.SurfaceClaude),
	}, capabilitypack.SurfaceAgents)
}

func projectUninstallAdapters() map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: projectOfflineAdapter(capabilitypack.SurfaceAgents),
		capabilitypack.SurfaceClaude: projectOfflineAdapter(capabilitypack.SurfaceClaude),
	}
}

func nativeProjectOfflineAdapter(surface capabilitypack.Surface) capabilitypack.SurfaceAdapter {
	if surface == capabilitypack.SurfaceClaude {
		return claudeProjectAdapter("")
	}
	return agents.NewSurfaceAdapter("", "", "", "")
}

func projectInstallAdapter(surface capabilitypack.Surface, catalogRoot, skillsRoot, rolesDir string) capabilitypack.SurfaceAdapter {
	home := filepath.Dir(filepath.Dir(skillsRoot))
	adapters := map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceClaude: claudeProjectAdapter(catalogRoot),
		capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(catalogRoot, skillsRoot, rolesDir, ""),
	}
	for host, adapter := range adapters {
		adapters[host] = discoveryAdapter(host, adapter, home, "")
	}
	if surface == "" {
		return capabilitypack.NewProjectSurfaceAdapterSet(adapters, capabilitypack.SurfaceAgents)
	}
	return adapters[surface]
}

func discoveryAdapter(surface capabilitypack.Surface, adapter capabilitypack.SurfaceAdapter, home, cwd string) capabilitypack.SurfaceAdapter {
	roots := map[capabilitypack.Surface]string{}
	if home != "" && home != "." {
		roots[capabilitypack.SurfaceAgents] = skilllayout.NewGlobalLayout(home).Root()
		roots[capabilitypack.SurfaceClaude] = claudecode.NewCanonicalLayout(home).SkillsDir
	}
	observer := skilldiscovery.Observer{Surface: surface, GlobalRoots: roots, WorkingDirectory: cwd}
	return capabilitypack.WithSkillDiscoveryObserver(adapter, observer.Observe)
}

func claudeProjectAdapter(catalogRoot string) capabilitypack.SurfaceAdapter {
	return claudecode.NewSurfaceAdapter(catalogRoot, claudecode.NewCanonicalLayout(""), "", "", nil, nil)
}

func renderProjectStatus(cmd *cobra.Command, report capabilitypack.JSONProjectStatusReport) error {
	if finding, absent := report.ContractAbsentFinding(); absent {
		return renderProjectContractAbsent(cmd, finding)
	}
	for _, status := range report.Packs {
		if err := renderProjectStatusHeader(cmd.OutOrStdout(), status); err != nil {
			return err
		}
		if err := renderProjectRuntimeEffects(cmd.OutOrStdout(), status.RuntimeEffects); err != nil {
			return err
		}
		if err := renderReadinessConditions(cmd.OutOrStdout(), status.Conditions); err != nil {
			return err
		}
	}
	return nil
}

func renderProjectContractAbsent(cmd *cobra.Command, finding capabilitypack.ProjectVerificationFinding) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Finding: %s: %s\nRemediation: %s\n", finding.Code, finding.Detail, finding.Remediation)
	return err
}

func renderProjectRuntimeEffects(w io.Writer, effects []capabilitypack.ProjectRuntimeEffectStatus) error {
	for _, effect := range effects {
		if _, err := fmt.Fprintf(w, "Runtime effect: %s %s %s coverage=%s", effect.Category, effect.Resource, effect.Detail, effect.Coverage); err != nil {
			return err
		}
		if effect.GlobalVersion != "" {
			if _, err := fmt.Fprintf(w, " global_version=%s", effect.GlobalVersion); err != nil {
				return err
			}
		}
		if effect.Conflict != "" {
			if _, err := fmt.Fprintf(w, " conflict=%s", effect.Conflict); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	return nil
}

func renderProjectInstallBlockers(blockers []capabilitypack.ProjectInstallBlocker) string {
	if len(blockers) == 0 {
		return "none"
	}
	values := make([]string, 0, len(blockers))
	for _, blocker := range blockers {
		values = append(values, blocker.Code+": "+blocker.Detail)
	}
	return strings.Join(values, "; ")
}

// Project inspection never fails global status: a failure is reported on
// stderr so the global rows still print.
func currentProjectStatuses(cmd *cobra.Command, opts Options, workstationResolver *workstation.Resolver, facade capabilitypack.Facade, surface capabilitypack.Surface) []capabilitypack.JSONProjectPackStatus {
	snapshot, err := workstationResolver.Resolve(workstation.Options{})
	if err == nil {
		var projectRoot string
		projectRoot, err = currentProjectRoot(snapshot)
		var absent capabilitypack.ProjectNotFoundError
		if errors.As(err, &absent) {
			return nil
		}
		if err == nil {
			var report capabilitypack.JSONProjectStatusReport
			report, err = facade.InspectProjectStatus(cmd.Context(), capabilitypack.ProjectStatusRequest{
				ProjectRoot: projectRoot, PackyHome: snapshot.PackyHome(),
				Adapters: projectStatusAdapters(cmd.Context(), opts, snapshot), Resolver: projectExecutableResolver(opts, snapshot),
			})
			if err == nil {
				return slices.DeleteFunc(report.Packs, func(status capabilitypack.JSONProjectPackStatus) bool {
					return status.Installation == capabilitypack.ProjectInstallationAbsent || surface != "" && status.Surface != surface
				})
			}
		}
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Project installations unavailable: %v\nInspect them with: packy status --project\n", err)
	return nil
}

func renderPackStatusOverview(cmd *cobra.Command, report capabilitypack.StatusReport, project []capabilitypack.JSONProjectPackStatus) error {
	writer := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "PACK\tCATALOG\tSURFACE\tSCOPE\tINTENT\tCONFIGURED\tAUTHORIZED\tUSABLE\tACTION")
	for _, entry := range report.Entries {
		fmt.Fprintf(writer, "%s\t%s\t%s\tglobal\t%s\t%s\t%s\t%s\t%s\n", entry.Pack.ID, packCatalog(entry.Pack.CatalogRef), entry.Surface, renderIntent(entry.Intent), entry.Readiness.Configured, entry.Readiness.Authorized, entry.Readiness.Usable, renderRequirementAction(entry.Conditions, renderStatusAction(entry)))
	}
	for _, status := range project {
		fmt.Fprintf(writer, "%s\t%s\t%s\tproject\t%s at version %s\t%s\t%s\t%s\t%s\n", status.Pack.ID, packCatalog(status.Pack.CatalogRef), status.Surface, status.Installation, status.Pack.Version, status.Readiness.Configured, status.Readiness.Authorized, status.Readiness.Usable, renderRequirementAction(status.Conditions, renderPendingAction(status.PendingHumanActions)))
	}
	return writer.Flush()
}

func renderPackStatusVerbose(cmd *cobra.Command, entry capabilitypack.StatusEntry, focused *capabilitypack.ResourceStatus, projectInstalled bool) error {
	if err := renderPackStatusHeader(cmd.OutOrStdout(), entry, projectInstalled); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Evidence: %s\n", renderPendingAction(entry.Evidence)); err != nil {
		return err
	}
	if entry.HistoricalEvidence.Available {
		if err := renderResourceDefinitions(cmd.OutOrStdout(), entry.Contract.ResourceDefinitions); err != nil {
			return err
		}
	}
	if entry.HistoricalEvidence.Message != "" {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Historical evidence: unavailable; %s\n", entry.HistoricalEvidence.Message); err != nil {
			return err
		}
	}
	if entry.Intent.Active {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Activation role: %s\n", entry.ActivationRole); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Selection mode: %s\n", entry.Intent.Selection.Mode); err != nil {
			return err
		}
		if entry.HistoricalEvidence.Message != "" {
			for _, resource := range entry.Intent.Resources {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Receipt resource: %s\n", resource); err != nil {
					return err
				}
			}
		}
		for _, selection := range entry.ResourceSelections {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resource selection: %s role=%s dependency_chain=%s\n",
				selection.Resource, selection.Role, renderIdentityChain(selection.DependencyChain)); err != nil {
				return err
			}
		}
	}
	for _, resource := range entry.Resources {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resource readiness: %s role=%s dependency_chain=%s configured=%s authorized=%s usable=%s projections=%d/%d blockers=%s\n",
			resource.Resource, resource.Role, renderIdentityChain(resource.DependencyChain),
			readinessValue(resource.Readiness.Configured),
			readinessValue(resource.Readiness.Authorized),
			readinessValue(resource.Readiness.Usable),
			resource.Projections.Verified, projectionCount(resource.Projections), renderPendingAction(resource.Blockers)); err != nil {
			return err
		}
	}
	if err := writeFocusedResource(cmd.OutOrStdout(), focused); err != nil {
		return err
	}
	if err := renderReadinessConditions(cmd.OutOrStdout(), entry.Conditions); err != nil {
		return err
	}
	optionalAuthorities := append([]capabilitypack.OptionalAuthorityObservation(nil), entry.OptionalAuthorities...)
	sort.Slice(optionalAuthorities, func(i, j int) bool {
		if optionalAuthorities[i].ModeID != optionalAuthorities[j].ModeID {
			return optionalAuthorities[i].ModeID < optionalAuthorities[j].ModeID
		}
		return optionalAuthorities[i].Authority < optionalAuthorities[j].Authority
	})
	for _, authority := range optionalAuthorities {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Optional authority: mode=%s authority=%s state=%s fallback=%s\n", authority.ModeID, authority.Authority, authority.State, authority.Fallback); err != nil {
			return err
		}
	}
	for _, projection := range entry.ProjectionDetails {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Projection: %s target=%s owner=%s health=%s observed=%s desired=%s\n", projection.ID, projection.Target, projection.Owner, projection.Health, projection.ObservedFingerprint, projection.DesiredFingerprint); err != nil {
			return err
		}
	}
	if entry.HistoricalEvidence.Message != "" {
		return nil
	}
	if err := renderPackContract(cmd, entry.Contract); err != nil {
		return err
	}
	return renderRuntimeModes(cmd, entry.RuntimeModes)
}

func renderReadinessConditions(w io.Writer, conditions []capabilitypack.ReadinessCondition) error {
	for _, condition := range conditions {
		if _, err := fmt.Fprintf(w, "Readiness condition: type=%s scope=%s pack=%s surface=%s dimension=%s value=%s reason=%s message=%s evidence=%s observed_at=%s validity_identity=%s\n", condition.Type, condition.Scope.Kind, condition.Scope.Pack, condition.Scope.Surface, condition.Dimension, condition.Value, condition.Reason, condition.Message, renderPendingAction(condition.Evidence), condition.Freshness.ObservedAt, condition.Freshness.ValidityIdentity); err != nil {
			return err
		}
	}
	return nil
}

func receiptOwnershipCount(projections []capabilitypack.ProjectionStatus) int {
	count := 0
	for _, projection := range projections {
		if projection.Owner == "packy" {
			count++
		}
	}
	return count
}

func receiptDriftCount(projections []capabilitypack.ProjectionStatus) int {
	count := 0
	for _, projection := range projections {
		if projection.Owner == "packy" && projection.Health != capabilitypack.ProjectionVerified {
			count++
		}
	}
	return count
}

func projectionCount(summary capabilitypack.ProjectionSummary) int {
	return summary.Verified + summary.Missing + summary.Drifted + summary.Ambiguous + summary.Unmanaged
}

func renderIdentityChain(chain []capabilitypack.ResourceIdentity) string {
	if len(chain) == 0 {
		return "none"
	}
	values := make([]string, 0, len(chain))
	for _, identity := range chain {
		values = append(values, identity.String())
	}
	return strings.Join(values, " -> ")
}

func renderRuntimeModes(cmd *cobra.Command, modes []capabilitypack.RuntimeModeResult) error {
	for _, mode := range modes {
		fallbackState := "none"
		if mode.FallbackState != nil {
			fallbackState = string(*mode.FallbackState)
		}
		if _, err := fmt.Fprintf(
			cmd.OutOrStdout(),
			"Runtime mode: resource=%s mode=%s role=%s state=%s on_unavailable=%s fallback=%s fallback_mode=%s fallback_state=%s affected=%s\n",
			mode.ResourceID, mode.ModeID, mode.Role, mode.State, mode.OnUnavailable,
			mode.Fallback.Kind, factOrNone(mode.Fallback.Mode), fallbackState, joinFacts(mode.Affected),
		); err != nil {
			return err
		}
		for _, requirement := range mode.Requirements {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Requirement: kind=%s id=%s version=%s\n", requirement.Kind, requirement.ID, factOrNone(requirement.Version)); err != nil {
				return err
			}
		}
		for _, authority := range mode.Authorities {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Authority: kind=%s scope=%s\n", authority.Kind, factOrNone(string(authority.Scope))); err != nil {
				return err
			}
		}
		for _, effect := range mode.Effects {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Effect: kind=%s scope=%s\n", effect.Kind, factOrNone(string(effect.Scope))); err != nil {
				return err
			}
		}
		for _, observation := range mode.Evidence.Requirements {
			if _, err := fmt.Fprintf(
				cmd.OutOrStdout(),
				"  Requirement evidence: kind=%s id=%s state=%s reason=%s observed_at=%s observer_revision=%s redacted_identity=%s\n",
				observation.Kind, observation.ID, observation.State, observation.Reason, observation.ObservedAt,
				observation.ObserverRevision, factOrNone(observation.RedactedIdentity),
			); err != nil {
				return err
			}
		}
		for _, observation := range mode.Evidence.Authorities {
			if _, err := fmt.Fprintf(
				cmd.OutOrStdout(),
				"  Authority evidence: kind=%s scope=%s state=%s reason=%s observed_at=%s observer_revision=%s redacted_identity=%s\n",
				observation.Kind, observation.Scope, observation.State, observation.Reason, observation.ObservedAt,
				observation.ObserverRevision, factOrNone(observation.RedactedIdentity),
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func statusSelectedResourceCount(entry capabilitypack.StatusEntry) int {
	if entry.IntentPresent {
		return len(entry.Intent.Resources)
	}
	return len(entry.Resources)
}

func packCatalog(ref capabilitypack.CatalogRef) string {
	if ref.Repository == "" {
		return "-"
	}
	return ref.Repository
}

func renderRequirementAction(conditions []capabilitypack.ReadinessCondition, action string) string {
	missing := capabilitypack.MissingExternalRequirements(conditions)
	switch len(missing) {
	case 0:
		return action
	case 1:
		return "needs " + missing[0]
	default:
		return fmt.Sprintf("needs %s +%d", missing[0], len(missing)-1)
	}
}

func renderStatusAction(entry capabilitypack.StatusEntry) string {
	if entry.UpdateAvailable {
		action := "update to " + entry.Pack.Version
		if !entry.UpdateActionAvailable {
			action = "catalog version " + entry.Pack.Version + "; update unavailable on this surface"
		}
		if entry.HistoricalEvidence.Message != "" {
			action += "; historical evidence unavailable"
		}
		return action
	}
	return renderPendingAction(entry.PendingHumanActions)
}

func renderUpdateAvailability(entry capabilitypack.StatusEntry) string {
	if !entry.UpdateAvailable {
		return "no"
	}
	return fmt.Sprintf("yes (%s -> %s)", entry.Intent.Version, entry.Pack.Version)
}

func renderIntent(intent capabilitypack.IntentStatus) string {
	if !intent.Active {
		return "inactive"
	}
	if intent.Version == "" {
		return fmt.Sprintf("active at revision %d", intent.Revision)
	}
	return fmt.Sprintf("active at version %s, revision %d", intent.Version, intent.Revision)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func renderPendingAction(actions []string) string {
	if len(actions) == 0 {
		return "none"
	}
	return strings.Join(actions, "; ")
}

func newPackListCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use: "list", Short: "List available capability packs", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			catalog, err := discoverPackCatalog(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			packs, err := catalog.ListCurrent(cmd.Context())
			if err != nil {
				return err
			}
			if jsonOutput {
				return renderPackListJSON(cmd.OutOrStdout(), packs)
			}
			writer := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(writer, "PACK\tVERSION\tCATALOG\tDESCRIPTION\tAVAILABLE ON")
			weaker := false
			for _, pack := range packs {
				surfaces := make([]string, len(pack.Surfaces))
				for i, surface := range pack.Surfaces {
					surfaces[i] = string(surface)
				}
				label, marked := catalogColumn(catalog, pack.CatalogRef)
				weaker = weaker || marked
				fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", pack.ID, pack.Version, label, pack.Description, strings.Join(surfaces, ", "))
			}
			if err := writer.Flush(); err != nil {
				return err
			}
			return renderAccessControlledNote(cmd.OutOrStdout(), weaker)
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	return cmd
}

const verboseWithJSON = "--verbose is not accepted with --json; JSON already carries the complete evidence"

func newPackShowCommand(opts Options, workstationResolver *workstation.Resolver) *cobra.Command {
	var jsonOutput, verbose bool
	var surface string
	cmd := &cobra.Command{
		Use: "show <pack>", Short: "Show a capability pack",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return err
			}
			if verbose && jsonOutput {
				return usageErrorf(verboseWithJSON)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("surface") {
				catalog, err := discoverPackCatalog(cmd.Context(), opts, workstationResolver)
				if err != nil {
					return err
				}
				report, err := catalog.DiscoverSkills(cmd.Context(), args[0], capabilitypack.Surface(surface))
				if err != nil {
					return err
				}
				return renderSkillDiscovery(cmd.OutOrStdout(), report, jsonOutput)
			}
			facade, err := activationFacade(cmd.Context(), opts, workstationResolver)
			if err != nil {
				return err
			}
			report, err := facade.Show(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if jsonOutput {
				return renderPackShowJSON(cmd.OutOrStdout(), report)
			}
			return renderPackShowHuman(cmd.OutOrStdout(), report, verbose)
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "Print the complete surface contracts instead of the resource summary")
	cmd.Flags().StringVar(&surface, "surface", "", "Discover current catalog skills for agents or claude without preparing resources")
	return cmd
}

type packComposition struct {
	catalog     capabilitypack.Catalog
	state       capabilitypack.StateLayout
	skills      skilllayout.GlobalLayout
	catalogRoot string
	agents      agents.CanonicalLayout

	claude claudecode.CanonicalLayout
	tools  toolbin.PATHResolver
	engram engrambin.Acquirer
}

func resolvePackComposition(ctx context.Context, opts Options, workstationResolver *workstation.Resolver) (packComposition, error) {
	snapshot, err := workstationResolver.Resolve(workstation.Options{})
	if err != nil {
		return packComposition{}, err
	}
	sources, err := resolveInvocationSources(ctx, opts, snapshot)
	if err != nil {
		return packComposition{}, err
	}
	catalogRoot := sources.catalogRoot
	catalog, err := loadInvocationCatalog(ctx, sources)
	if err != nil {
		return packComposition{}, err
	}
	engramAcquirer := engrambin.NewAcquirer(snapshot.HomebrewPrefix())
	if opts.EngramFormulaInspector != nil {
		engramAcquirer = engramAcquirer.WithFormulaInspector(opts.EngramFormulaInspector)
	}
	return packComposition{
		catalog:     catalog,
		state:       capabilitypack.NewStateLayout(snapshot.PackyHome()),
		skills:      skilllayout.NewGlobalLayout(snapshot.Home()),
		catalogRoot: catalogRoot,
		agents:      agents.NewCanonicalLayout(snapshot.Home()),

		claude: claudecode.NewCanonicalLayout(snapshot.Home()),
		tools:  toolbin.NewPATHResolver(opts.Runner.LookPath),
		engram: engramAcquirer,
	}, nil
}

func externalToolAcquirers(engram engrambin.Acquirer) map[capabilitypack.SurfaceCapabilityType]capabilitypack.ExecutableAcquirer {
	return map[capabilitypack.SurfaceCapabilityType]capabilitypack.ExecutableAcquirer{
		capabilitypack.SurfaceCapabilityExternalExecutableAcquisition: engram,
	}
}

// loadInvocationCatalog preserves source selection intent while the catalog owns
// the transaction spanning validation, discovery, and later resource reads.
func loadInvocationCatalog(ctx context.Context, sources invocationSources) (capabilitypack.Catalog, error) {
	catalogRoot := sources.catalogRoot
	if !sources.isDefault && sources.candidate == nil {
		return capabilitypack.DiscoverForDurableIntents(ctx, catalogRoot)
	}
	var selected []capabilitypack.SelectedSnapshot
	for _, snapshot := range append([]catalogstore.Snapshot{sources.snapshot}, sources.others...) {
		ref, err := snapshotCatalogRef(snapshot)
		if err != nil {
			return capabilitypack.Catalog{}, err
		}
		selected = append(selected, capabilitypack.SelectedSnapshot{Root: snapshot.Root, Ref: ref, Trust: sources.trust[ref.Repository]})
	}
	if sources.candidate != nil {
		return capabilitypack.DiscoverRetainedForDurableIntents(ctx, selected, func(ctx context.Context, ref capabilitypack.CatalogRef) (string, error) {
			if ref.Repository != selected[0].Ref.Repository {
				return "", fmt.Errorf("catalog %s is outside this candidate workspace", ref.Repository)
			}
			return sources.candidate.Resolve(ctx, ref.Commit)
		})
	}
	return capabilitypack.DiscoverRetainedForDurableIntents(ctx, selected, func(_ context.Context, ref capabilitypack.CatalogRef) (string, error) {
		return resolveRetainedSnapshot(sources.store, ref)
	})
}

func snapshotCatalogRef(snapshot catalogstore.Snapshot) (capabilitypack.CatalogRef, error) {
	repository, err := catalogstore.ParseRepository(snapshot.Index.Source.Repository)
	if err != nil {
		return capabilitypack.CatalogRef{}, err
	}
	return capabilitypack.CatalogRef{Repository: repository.String(), Commit: snapshot.Commit}, nil
}

// packSnapshot returns the root and catalog identity of the Catalog Snapshot
// that provides packID.
func packSnapshot(store *catalogstore.Store, packID, snapshotID string) (string, capabilitypack.CatalogRef, error) {
	snapshot, err := store.Providing(packID, snapshotID)
	if err != nil {
		return "", capabilitypack.CatalogRef{}, err
	}
	ref, err := snapshotCatalogRef(snapshot)
	return snapshot.Root, ref, err
}

func resolveRetainedSnapshot(store *catalogstore.Store, ref capabilitypack.CatalogRef) (string, error) {
	repository, err := catalogstore.ParseRepository(ref.Repository)
	if err != nil {
		return "", err
	}
	return store.Resolve(repository, ref.Commit)
}

func discoverPackCatalog(ctx context.Context, opts Options, workstationResolver *workstation.Resolver) (capabilitypack.Catalog, error) {
	composition, err := resolvePackComposition(ctx, opts, workstationResolver)
	if err != nil {
		return capabilitypack.Catalog{}, err
	}
	return composition.catalog, nil
}

func joinSurfaces(values []capabilitypack.Surface) string {
	items := make([]string, len(values))
	for i, value := range values {
		items[i] = string(value)
	}
	return strings.Join(items, ", ")
}
func joinOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}
