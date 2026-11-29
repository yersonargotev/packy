package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/capabilitypack"
)

// lifecycleWords names one global lifecycle operation in a Lifecycle summary.
type lifecycleWords struct {
	plan, past, state string
}

var globalLifecycleWords = map[capabilitypack.Operation]lifecycleWords{
	capabilitypack.OperationActivate:   {plan: "Activation", past: "Activated", state: "active"},
	capabilitypack.OperationUpdate:     {plan: "Update", past: "Updated", state: "current"},
	capabilitypack.OperationDeactivate: {plan: "Deactivation", past: "Deactivated", state: "inactive"},
}

// summaryPackVersion is the Pack version a summary names: the active version
// a deactivation removes, otherwise the version the plan converges to.
func summaryPackVersion(plan capabilitypack.ReconciliationPlan) string {
	if plan.Operation() == capabilitypack.OperationDeactivate {
		return plan.OldVersion()
	}
	return plan.Pack().Version
}

// renderActivationPlanSummary prints the Lifecycle summary of a global plan:
// the decision, what changes, what blocks it, and every action the user
// consents to.
func renderActivationPlanSummary(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, dryRun bool) error {
	words := globalLifecycleWords[plan.Operation()]
	version := summaryPackVersion(plan)
	var b strings.Builder
	if plan.NoOp() && len(plan.Blockers()) == 0 {
		fmt.Fprintf(&b, "%s %s on %s is already %s; no changes\n", plan.Pack().ID, version, plan.Surface(), words.state)
		writePendingHumanActions(&b, plan.PendingHumanActions())
		return writeSummary(cmd, &b)
	}
	heading := words.plan + " plan"
	if dryRun {
		heading = words.plan + " dry-run plan"
	}
	fmt.Fprintf(&b, "%s %s\nPack: %s %s\nSurface: %s\n", heading, plan.ID(), plan.Pack().ID, version, plan.Surface())
	if plan.Operation() == capabilitypack.OperationUpdate {
		fmt.Fprintf(&b, "Version: %s -> %s (catalog-current)\n", plan.OldVersion(), plan.Pack().Version)
	}
	selection := plan.Selection()
	fmt.Fprintf(&b, "Selection mode: %s\n", selection.Mode)
	for _, root := range selection.Roots {
		fmt.Fprintf(&b, "Selection root: %s\n", root)
	}
	structured := plan.JSONReport(dryRun)
	for _, origin := range structured.SensitiveEffects {
		chain := renderIdentityChain(origin.DependencyChain)
		for _, authority := range origin.PromptAuthorities {
			fmt.Fprintf(&b, "Authority origin: %s pack=%s resource=%s root=%s dependency_chain=%s\n", authority, origin.Pack, origin.Resource, origin.Root, chain)
		}
		for _, authority := range origin.RuntimeAuthorities {
			fmt.Fprintf(&b, "Runtime authority origin: mode=%s kind=%s scope=%s pack=%s resource=%s root=%s dependency_chain=%s\n", authority.ModeID, authority.Kind, factOrNone(string(authority.Scope)), origin.Pack, origin.Resource, origin.Root, chain)
		}
		for _, effect := range origin.RuntimeEffects {
			fmt.Fprintf(&b, "Sensitive effect origin: mode=%s kind=%s scope=%s pack=%s resource=%s root=%s dependency_chain=%s\n", effect.ModeID, effect.Kind, factOrNone(string(effect.Scope)), origin.Pack, origin.Resource, origin.Root, chain)
		}
	}
	contract := plan.LifecycleContract()
	if len(contract.PromptAuthorities) > 0 {
		fmt.Fprintf(&b, "Invocation-time prompt authority: %s\n", joinFacts(contract.PromptAuthorities))
	}
	if contract.AuthorityDisclosure != "" {
		fmt.Fprintf(&b, "%s\n", contract.AuthorityDisclosure)
	}
	diff := structured.ContractDiff
	fmt.Fprintf(&b, "Contract diff: added=%s changed=%s removed=%s", joinFacts(diff.Added), joinFacts(diff.Changed), joinFacts(diff.Removed))
	if !diff.BaselineAvailable {
		fmt.Fprintf(&b, " (baseline unavailable: %s)", diff.UnavailableReason)
	}
	b.WriteString("\n")
	if readiness := plan.Readiness(); readiness != (capabilitypack.ReadinessStatus{}) {
		fmt.Fprintf(&b, "Expected readiness: configured=%s, authorized=%s, usable=%s\n", readinessValue(readiness.Configured), readinessValue(readiness.Authorized), readinessValue(readiness.Usable))
	}
	for _, blocker := range plan.Blockers() {
		fmt.Fprintf(&b, "Blocker: %s %s — %s\n", blocker.Kind, blocker.Subject, blocker.Detail)
	}
	disposition := plan.Disposition()
	fmt.Fprintf(&b, "Plan disposition: %s\n", disposition)
	switch {
	case disposition == capabilitypack.PlanBlocked:
		return writeSummary(cmd, &b)
	case disposition == capabilitypack.PlanMixed:
		b.WriteString("Applicable actions (not applied while required blockers remain):\n")
	case plan.NoOp():
		b.WriteString("Already converged: no approval or Apply required.\n")
		return writeSummary(cmd, &b)
	}
	for _, phase := range structured.Phases {
		if len(phase.Actions) == 0 {
			continue
		}
		approval := "no approval required"
		if phase.ApprovalRequired {
			approval = "approval required"
		}
		fmt.Fprintf(&b, "Phase: %s (%s)\n", phase.Kind, approval)
		for _, action := range phase.Actions {
			fmt.Fprintf(&b, "  - %s\n", action.Description)
		}
	}
	writePendingHumanActions(&b, plan.PendingHumanActions())
	return writeSummary(cmd, &b)
}

// renderApplyResultSummary ends a verified global Apply with one result line.
func renderApplyResultSummary(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, result capabilitypack.ApplyResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Readiness: configured=%s, authorized=%s, usable=%s\n", readinessValue(result.Readiness.Configured), readinessValue(result.Readiness.Authorized), readinessValue(result.Readiness.Usable))
	writePendingHumanActions(&b, result.PendingHumanActions)
	fmt.Fprintf(&b, "%s %s %s on %s: %d projections verified\n", globalLifecycleWords[plan.Operation()].past, plan.Pack().ID, summaryPackVersion(plan), plan.Surface(), result.Projections)
	return writeSummary(cmd, &b)
}

// renderPackStatusSummary prints the status header and only the projections
// that need attention.
func renderPackStatusSummary(cmd *cobra.Command, entry capabilitypack.StatusEntry, focused *capabilitypack.ResourceStatus) error {
	var b strings.Builder
	if err := renderPackStatusHeader(&b, entry); err != nil {
		return err
	}
	if entry.HistoricalEvidence.Message != "" {
		fmt.Fprintf(&b, "Historical evidence: unavailable; %s\n", entry.HistoricalEvidence.Message)
	}
	if focused != nil {
		fmt.Fprintf(&b, "Focused resource: %s configured=%s authorized=%s usable=%s\n", focused.Resource, readinessValue(focused.Readiness.Configured), readinessValue(focused.Readiness.Authorized), readinessValue(focused.Readiness.Usable))
	}
	for _, projection := range entry.ProjectionDetails {
		if projection.Health != capabilitypack.ProjectionVerified {
			fmt.Fprintf(&b, "Projection: %s target=%s owner=%s health=%s observed=%s desired=%s\n", projection.ID, projection.Target, projection.Owner, projection.Health, projection.ObservedFingerprint, projection.DesiredFingerprint)
		}
	}
	return writeSummary(cmd, &b)
}

// renderPackStatusHeader prints the status lines both views share, from the
// Pack identity through the pending human actions.
func renderPackStatusHeader(w io.Writer, entry capabilitypack.StatusEntry) error {
	_, err := fmt.Fprintf(w, "%s %s on %s\nCatalog: %s\nIntent: %s\nLifecycle state: %s\nUpdate available: %s\nResources: %d selected\nReadiness: configured=%s, authorized=%s, usable=%s\nControlled runtime check: %s result=%s observed_at=%s\nReceipt ownership: %d projected paths\nDrift: %d projections\nProjections: %d verified; %d drifted; %d ambiguous; %d missing; %d unmanaged\nBlockers: %s\nPending human actions: %s\n", entry.Pack.ID, entry.Pack.Version, entry.Surface, packCatalog(entry.Pack.CatalogRef), renderIntent(entry.Intent), entry.LifecycleState, renderUpdateAvailability(entry), statusSelectedResourceCount(entry), readinessValue(entry.Readiness.Configured), readinessValue(entry.Readiness.Authorized), readinessValue(entry.Readiness.Usable), entry.ControlledCheck.State, entry.ControlledCheck.Result, entry.ControlledCheck.ObservedAt, receiptOwnershipCount(entry.ProjectionDetails), receiptDriftCount(entry.ProjectionDetails), entry.Projections.Verified, entry.Projections.Drifted, entry.Projections.Ambiguous, entry.Projections.Missing, entry.Projections.Unmanaged, renderPendingAction(entry.Blockers), renderPendingAction(entry.PendingHumanActions))
	return err
}

// renderProjectInstallSummary prints the Lifecycle summary of a project
// install or update preview.
func renderProjectInstallSummary(cmd *cobra.Command, report capabilitypack.JSONProjectInstallPreview, dryRun bool) error {
	if report.Disposition == capabilitypack.ProjectInstallConverged && len(report.Blockers) == 0 {
		return renderProjectNoChange(cmd, report.Pack, report.Surface, "installed")
	}
	header := "Project install preview"
	if dryRun {
		header = "Project install dry-run"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nProject root: %s\nPack: %s %s\nSurface: %s\nSelection: %s (%d resources)\n", header, report.ProjectRoot, report.Pack.ID, report.Pack.Version, report.Surface, report.Selection.Mode, len(report.Selection.Resources))
	for _, projection := range report.Projections {
		fmt.Fprintf(&b, "Projection: %s -> %s mode=%s observed=%s\n", projection.Resource, projection.Target, projection.Mode, projection.ObservedState)
		if client := projection.ClientProjection; client != nil {
			fmt.Fprintf(&b, "Custom-agent projection: %s client=%s scope=project supported_scopes=%s\n", projection.Resource, client.Client, strings.Join(client.Scopes, ", "))
		}
	}
	for _, projection := range report.Retirements {
		fmt.Fprintf(&b, "Retirement: %s -> %s observed=%s\n", projection.Resource, projection.Target, projection.ObservedState)
	}
	for _, change := range report.SensitiveChanges {
		fmt.Fprintf(&b, "Sensitive change: %s %s on %s (%s); %s\n", change.Change, change.Resource, change.Surface, change.Category, change.Detail)
	}
	if len(report.Requirements) > 0 {
		fmt.Fprintf(&b, "Requirements: %s\n", strings.Join(report.Requirements, ", "))
	}
	fmt.Fprintf(&b, "Expected readiness: configured=%s, authorized=%s, usable=%s\n", report.ExpectedReadiness.Configured, report.ExpectedReadiness.Authorized, report.ExpectedReadiness.Usable)
	if len(report.Blockers) == 0 {
		b.WriteString("Blockers: none\n")
	} else {
		b.WriteString("Blockers:\n")
		for _, blocker := range report.Blockers {
			fmt.Fprintf(&b, "  - %s: %s; remediation: %s\n", blocker.Code, blocker.Detail, blocker.Remediation)
		}
	}
	fmt.Fprintf(&b, "Disposition: %s\n", report.Disposition)
	return writeSummary(cmd, &b)
}

// renderProjectInstallResultSummary ends a project install or update Apply
// with one result line.
func renderProjectInstallResultSummary(cmd *cobra.Command, report capabilitypack.JSONProjectInstallPreview, result capabilitypack.ProjectInstallApplyResult, verb string, readiness bool) error {
	if result.Status == "no-op" {
		return renderProjectNoChange(cmd, report.Pack, report.Surface, "installed")
	}
	var b strings.Builder
	if readiness {
		fmt.Fprintf(&b, "Readiness: configured=%s, authorized=%s, usable=%s\n", result.Readiness.Configured, result.Readiness.Authorized, result.Readiness.Usable)
	}
	fmt.Fprintf(&b, "%s %s %s on %s in project: %d projections verified\n", verb, report.Pack.ID, report.Pack.Version, report.Surface, len(report.Projections))
	return writeSummary(cmd, &b)
}

// renderProjectUninstallResultSummary ends a project uninstall Apply with one
// result line.
func renderProjectUninstallResultSummary(cmd *cobra.Command, report capabilitypack.JSONProjectUninstallPreview) error {
	location := "on " + string(report.Surface) + " in project"
	if report.Scope == capabilitypack.ProjectUninstallPack {
		location = "in project"
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Uninstalled %s %s %s: %d projections verified\n", report.Pack.ID, report.Pack.Version, location, len(report.Projections))
	return err
}

// renderProjectActivationSummary prints a personal project activation preview
// with every approval category and runtime effect it asks consent for.
func renderProjectActivationSummary(cmd *cobra.Command, preview capabilitypack.JSONProjectActivationPreview) error {
	if preview.Disposition == capabilitypack.ProjectActivationConverged {
		return renderProjectNoChange(cmd, preview.Pack, preview.Surface, "active")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Project activation preview\nProject root: %s\nPack: %s %s\nSurface: %s\nRuntime activation: %s\n", preview.ProjectRoot, preview.Pack.ID, preview.Pack.Version, preview.Surface, preview.Disposition)
	for _, category := range preview.Categories {
		fmt.Fprintf(&b, "Approval category: %s (%d declared facts)\n", category.Kind, len(category.Details))
		for _, detail := range category.Details {
			fmt.Fprintf(&b, "  - %s: %s\n", detail.Resource, detail.Detail)
		}
	}
	if err := renderProjectRuntimeEffects(&b, preview.RuntimeEffects); err != nil {
		return err
	}
	fmt.Fprintf(&b, "Expected readiness: configured=%s, authorized=%s, usable=%s\n", preview.ExpectedReadiness.Configured, preview.ExpectedReadiness.Authorized, preview.ExpectedReadiness.Usable)
	return writeSummary(cmd, &b)
}

// renderProjectNoChange is the single line of a project operation that
// changes nothing.
func renderProjectNoChange(cmd *cobra.Command, pack capabilitypack.ProjectManifestPack, surface capabilitypack.Surface, state string) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s on %s is already %s in the project; no changes\n", pack.ID, pack.Version, surface, state)
	return err
}

func writePendingHumanActions(b *strings.Builder, actions []string) {
	if len(actions) == 0 {
		return
	}
	b.WriteString("Pending human actions:\n")
	for _, action := range actions {
		fmt.Fprintf(b, "  - %s\n", action)
	}
}

func writeSummary(cmd *cobra.Command, b *strings.Builder) error {
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}
