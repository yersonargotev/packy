package cli

import (
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectinstall"
)

type lifecycleWords struct {
	plan, past, state, outcome string
}

var globalLifecycleWords = map[capabilitypack.Operation]lifecycleWords{
	capabilitypack.OperationActivate:   {plan: "Activation", past: "Activated", state: "active", outcome: "verified"},
	capabilitypack.OperationUpdate:     {plan: "Update", past: "Updated", state: "current", outcome: "verified"},
	capabilitypack.OperationDeactivate: {plan: "Deactivation", past: "Deactivated", state: "inactive", outcome: "removed"},
}

func summaryPackVersion(plan capabilitypack.ReconciliationPlan) string {
	if plan.Operation() == capabilitypack.OperationDeactivate {
		return plan.OldVersion()
	}
	return plan.Pack().Version
}

func renderActivationPlanSummary(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, dryRun bool) error {
	words := globalLifecycleWords[plan.Operation()]
	version := summaryPackVersion(plan)
	var b strings.Builder
	if plan.NoOp() && len(plan.Blockers()) == 0 {
		if plan.PartialSelection() {
			fmt.Fprintf(&b, "The requested resources of %s %s on %s are already inactive; no changes\n", plan.Pack().ID, version, plan.Surface())
		} else {
			fmt.Fprintf(&b, "%s %s on %s is already %s; no changes\n", plan.Pack().ID, version, plan.Surface(), words.state)
		}
		if err := writePendingHumanActions(&b, plan.PendingHumanActions()); err != nil {
			return err
		}
		return writeSummary(cmd, &b)
	}
	heading := words.plan + " plan"
	if dryRun {
		heading = words.plan + " dry-run plan"
	}
	fmt.Fprintf(&b, "%s %s\nPack: %s %s\nSurface: %s\n", heading, plan.ID(), plan.Pack().ID, version, plan.Surface())
	if err := writeCatalogDisclosure(&b, plan.Catalog()); err != nil {
		return err
	}
	if plan.Operation() == capabilitypack.OperationUpdate {
		fmt.Fprintf(&b, "Version: %s -> %s (catalog-current)\n", plan.OldVersion(), plan.Pack().Version)
	}
	selection := plan.Selection()
	fmt.Fprintf(&b, "Selection mode: %s\n", selection.Mode)
	for _, root := range selection.Roots {
		fmt.Fprintf(&b, "Selection root: %s\n", root)
	}
	structured := plan.JSONReport(dryRun)
	if err := writeAuthorityOrigins(&b, structured.SensitiveEffects); err != nil {
		return err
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
	if err := writePlanBlockers(&b, plan.Blockers()); err != nil {
		return err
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
	if err := writePendingHumanActions(&b, plan.PendingHumanActions()); err != nil {
		return err
	}
	return writeSummary(cmd, &b)
}

func renderApplyResultSummary(cmd *cobra.Command, plan capabilitypack.ReconciliationPlan, result capabilitypack.ApplyResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Readiness: configured=%s, authorized=%s, usable=%s\n", readinessValue(result.Readiness.Configured), readinessValue(result.Readiness.Authorized), readinessValue(result.Readiness.Usable))
	if err := writePendingHumanActions(&b, result.PendingHumanActions); err != nil {
		return err
	}
	count := result.Projections
	if plan.Operation() == capabilitypack.OperationDeactivate {
		count = result.RemovedProjections
	}
	words := globalLifecycleWords[plan.Operation()]
	fmt.Fprintf(&b, "%s %s %s on %s: %s\n", words.past, plan.Pack().ID, summaryPackVersion(plan), plan.Surface(), projectionOutcome(count, words.outcome))
	return writeSummary(cmd, &b)
}

func renderPackStatusSummary(cmd *cobra.Command, entry capabilitypack.StatusEntry, focused *capabilitypack.ResourceStatus, projectInstalled bool) error {
	var b strings.Builder
	if err := renderPackStatusHeader(&b, entry, projectInstalled); err != nil {
		return err
	}
	if entry.HistoricalEvidence.Message != "" {
		fmt.Fprintf(&b, "Historical evidence: unavailable; %s\n", entry.HistoricalEvidence.Message)
	}
	if err := writeFocusedResource(&b, focused); err != nil {
		return err
	}
	for _, projection := range entry.ProjectionDetails {
		if projection.Health != capabilitypack.ProjectionVerified {
			fmt.Fprintf(&b, "Projection: %s target=%s owner=%s health=%s observed=%s desired=%s\n", projection.ID, projection.Target, projection.Owner, projection.Health, projection.ObservedFingerprint, projection.DesiredFingerprint)
		}
	}
	return writeSummary(cmd, &b)
}

func renderPackStatusHeader(w io.Writer, entry capabilitypack.StatusEntry, projectInstalled bool) error {
	if _, err := fmt.Fprintf(w, "%s %s on %s\nCatalog: %s\nIntent: %s\nLifecycle state: %s\n", entry.Pack.ID, entry.Pack.Version, entry.Surface, packCatalog(entry.Pack.CatalogRef), renderIntent(entry.Intent), entry.LifecycleState); err != nil {
		return err
	}
	if projectInstalled {
		if _, err := fmt.Fprintf(w, "Project installation: installed in <project-root>; see packy status %s --surface %s --project\n", entry.Pack.ID, entry.Surface); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "Update available: %s\nResources: %d selected\nReadiness: configured=%s, authorized=%s, usable=%s\nControlled runtime check: %s result=%s observed_at=%s\nReceipt ownership: %d projected paths\nDrift: %d projections\nProjections: %d verified; %d drifted; %d ambiguous; %d missing; %d unmanaged\nBlockers: %s\nPending human actions: %s\n", renderUpdateAvailability(entry), statusSelectedResourceCount(entry), readinessValue(entry.Readiness.Configured), readinessValue(entry.Readiness.Authorized), readinessValue(entry.Readiness.Usable), entry.ControlledCheck.State, entry.ControlledCheck.Result, entry.ControlledCheck.ObservedAt, receiptOwnershipCount(entry.ProjectionDetails), receiptDriftCount(entry.ProjectionDetails), entry.Projections.Verified, entry.Projections.Drifted, entry.Projections.Ambiguous, entry.Projections.Missing, entry.Projections.Unmanaged, renderPendingAction(entry.Blockers), renderPendingAction(entry.PendingHumanActions))
	return err
}

func renderProjectStatusSummary(cmd *cobra.Command, report capabilitypack.JSONProjectStatusReport) error {
	if finding, absent := report.ContractAbsentFinding(); absent {
		return renderProjectContractAbsent(cmd, finding)
	}
	var b strings.Builder
	for _, status := range report.Packs {
		if err := renderProjectStatusHeader(&b, status); err != nil {
			return err
		}
		for _, projection := range status.Projections {
			if projection.Health != string(capabilitypack.ProjectionVerified) {
				fmt.Fprintf(&b, "Projection: %s target=%s owner=%s health=%s observed=%s desired=%s\n", projection.Resource, projection.Target, projection.OwnerPack, projection.Health, projection.ObservedFingerprint, projection.DesiredFingerprint)
			}
		}
		var failed []capabilitypack.ReadinessCondition
		for _, condition := range status.Conditions {
			if condition.Value == capabilitypack.ReadinessFalse {
				failed = append(failed, condition)
			}
		}
		if err := renderReadinessConditions(&b, failed); err != nil {
			return err
		}
	}
	return writeSummary(cmd, &b)
}

func renderProjectStatusHeader(w io.Writer, status capabilitypack.JSONProjectPackStatus) error {
	_, err := fmt.Fprintf(w, "%s %s on %s (project)\nInstallation: %s\nRuntime activation: %s\nReadiness: configured=%s, authorized=%s, usable=%s\nControlled runtime check: %s result=%s observed_at=%s\nProjections: %d\nBlockers: %s\nPending human actions: %s\nEvidence: %s\n", status.Pack.ID, status.Pack.Version, status.Surface, status.Installation, status.Runtime, status.Readiness.Configured, status.Readiness.Authorized, status.Readiness.Usable, status.ControlledCheck.State, status.ControlledCheck.Result, status.ControlledCheck.ObservedAt, len(status.Projections), renderProjectInstallBlockers(status.Blockers), renderPendingAction(status.PendingHumanActions), renderPendingAction(status.Evidence))
	return err
}

func renderProjectInstallSummary(cmd *cobra.Command, report capabilitypack.ProjectInstallPlan, subject string, dryRun bool) error {
	if report.Disposition == capabilitypack.ProjectInstallConverged && len(report.Blockers) == 0 {
		return renderProjectNoChange(cmd, report.Pack, report.Surface, "installed")
	}
	header := previewHeader(subject, dryRun)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nProject root: %s\nPack: %s %s\nSurface: %s\n", header, report.ProjectRoot, report.Pack.ID, report.Pack.Version, report.Surface)
	if err := writeCatalogDisclosure(&b, report.Catalog); err != nil {
		return err
	}
	fmt.Fprintf(&b, "Selection: %s (%d resources)\n", report.Selection.Mode, len(report.Selection.Resources))
	if len(report.Projections) > summaryListLimit {
		fmt.Fprintf(&b, "Projections: %s (--verbose for the list)\n", countProjectionPlans(report.Projections, "to"))
	} else {
		for _, projection := range report.Projections {
			fmt.Fprintf(&b, "Projection: %s -> %s mode=%s observed=%s\n", projection.Resource, projection.Target, projection.Mode, projection.ObservedState)
			if client := projection.ClientProjection; client != nil {
				fmt.Fprintf(&b, "Custom-agent projection: %s client=%s scope=project supported_scopes=%s\n", projection.Resource, client.Client, strings.Join(client.Scopes, ", "))
			}
		}
	}
	if len(report.Retirements) > summaryListLimit {
		fmt.Fprintf(&b, "Retirements: %s (--verbose for the list)\n", countProjectionPlans(report.Retirements, "from"))
	} else {
		for _, projection := range report.Retirements {
			fmt.Fprintf(&b, "Retirement: %s -> %s observed=%s\n", projection.Resource, projection.Target, projection.ObservedState)
		}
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

func renderProjectInstallResultSummary(cmd *cobra.Command, report capabilitypack.ProjectInstallPlan, result projectinstall.Result, verb string, readiness bool) error {
	if result.Status == projectinstall.NoOp {
		return renderProjectNoChange(cmd, report.Pack, report.Surface, "installed")
	}
	var b strings.Builder
	if readiness {
		fmt.Fprintf(&b, "Readiness: configured=%s, authorized=%s, usable=%s\n", result.Readiness.Configured, result.Readiness.Authorized, result.Readiness.Usable)
	}
	fmt.Fprintf(&b, "%s %s %s on %s in project: %s\n", verb, report.Pack.ID, report.Pack.Version, report.Surface, projectionOutcome(result.Projections, "verified"))
	return writeSummary(cmd, &b)
}

func renderProjectUninstallResultSummary(cmd *cobra.Command, report capabilitypack.JSONProjectUninstallPreview, result capabilitypack.ProjectUninstallApplyResult) error {
	location := "on " + string(report.Surface) + " in project"
	if report.Scope == capabilitypack.ProjectUninstallPack {
		location = "in project"
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Uninstalled %s %s %s: %s\n", report.Pack.ID, report.Pack.Version, location, projectionOutcome(result.Projections, "removed"))
	return err
}

func previewHeader(subject string, dryRun bool) string {
	if dryRun {
		return subject + " dry-run"
	}
	return subject + " preview"
}

func projectionOutcome(count int, outcome string) string {
	noun := "projections"
	if count == 1 {
		noun = "projection"
	}
	return fmt.Sprintf("%d %s %s", count, noun, outcome)
}

func projectRecoverySummary(recovery capabilitypack.ProjectRecovery) string {
	if recovery.Operation == "" {
		return ""
	}
	if recovery.Committed {
		return fmt.Sprintf("Completed an interrupted %s of %s in project", recovery.Operation, recovery.PackID)
	}
	return fmt.Sprintf("Restored an interrupted %s of %s in project", recovery.Operation, recovery.PackID)
}

func renderProjectActivationSummary(cmd *cobra.Command, preview capabilitypack.JSONProjectActivationPreview) error {
	switch preview.Disposition {
	case capabilitypack.ProjectActivationConverged:
		return renderProjectNoChange(cmd, preview.Pack, preview.Surface, "active")
	case capabilitypack.ProjectActivationNotRequired:
		return renderProjectRuntimeNotRequired(cmd, preview.Pack, preview.Surface)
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

func renderProjectNoChange(cmd *cobra.Command, pack capabilitypack.ProjectManifestPack, surface capabilitypack.Surface, state string) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s on %s is already %s in the project; no changes\n", projectPackName(pack), surface, state)
	return err
}

func renderProjectRuntimeNotRequired(cmd *cobra.Command, pack capabilitypack.ProjectManifestPack, surface capabilitypack.Surface) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s on %s needs no runtime activation in the project; no changes\n", projectPackName(pack), surface)
	return err
}

func projectPackName(pack capabilitypack.ProjectManifestPack) string {
	if pack.Version == "" {
		return pack.ID
	}
	return pack.ID + " " + pack.Version
}

func writeAuthorityOrigins(w io.Writer, origins []capabilitypack.SensitiveEffectOrigin) error {
	for _, origin := range origins {
		chain := renderIdentityChain(origin.DependencyChain)
		for _, authority := range origin.PromptAuthorities {
			if _, err := fmt.Fprintf(w, "Authority origin: %s pack=%s resource=%s root=%s dependency_chain=%s\n", authority, origin.Pack, origin.Resource, origin.Root, chain); err != nil {
				return err
			}
		}
		for _, authority := range origin.RuntimeAuthorities {
			if _, err := fmt.Fprintf(w, "Runtime authority origin: mode=%s kind=%s scope=%s pack=%s resource=%s root=%s dependency_chain=%s\n", authority.ModeID, authority.Kind, factOrNone(string(authority.Scope)), origin.Pack, origin.Resource, origin.Root, chain); err != nil {
				return err
			}
		}
		for _, effect := range origin.RuntimeEffects {
			if _, err := fmt.Fprintf(w, "Sensitive effect origin: mode=%s kind=%s scope=%s pack=%s resource=%s root=%s dependency_chain=%s\n", effect.ModeID, effect.Kind, factOrNone(string(effect.Scope)), origin.Pack, origin.Resource, origin.Root, chain); err != nil {
				return err
			}
		}
	}
	return nil
}

func writePlanBlockers(w io.Writer, blockers []capabilitypack.PlanBlocker) error {
	for _, blocker := range blockers {
		if _, err := fmt.Fprintf(w, "Blocker: %s %s — %s\n  Remediation: %s\n", blocker.Kind, blocker.Subject, blocker.Detail, blocker.Remediation); err != nil {
			return err
		}
	}
	return nil
}

func writeFocusedResource(w io.Writer, focused *capabilitypack.ResourceStatus) error {
	if focused == nil {
		return nil
	}
	_, err := fmt.Fprintf(w, "Focused resource: %s configured=%s authorized=%s usable=%s\n", focused.Resource, readinessValue(focused.Readiness.Configured), readinessValue(focused.Readiness.Authorized), readinessValue(focused.Readiness.Usable))
	return err
}

func writePendingHumanActions(w io.Writer, actions []string) error {
	if len(actions) == 0 {
		return nil
	}
	if _, err := io.WriteString(w, "Pending human actions:\n"); err != nil {
		return err
	}
	for _, action := range actions {
		if _, err := fmt.Fprintf(w, "  - %s\n", action); err != nil {
			return err
		}
	}
	return nil
}

// summaryListLimit is the most resources a Lifecycle summary lists one per
// line; a longer list becomes counts by kind and target directory.
const summaryListLimit = 5

func countProjectionPlans(projections []capabilitypack.ProjectProjectionPlan, preposition string) string {
	resources := make([]capabilitypack.ResourceIdentity, len(projections))
	targets := make([]string, len(projections))
	for i, projection := range projections {
		resources[i], targets[i] = projection.Resource, projection.Target
	}
	return countProjections(resources, targets, preposition)
}

func countProjectionStatuses(projections []capabilitypack.ProjectProjectionStatus, preposition string) string {
	resources := make([]capabilitypack.ResourceIdentity, len(projections))
	targets := make([]string, len(projections))
	for i, projection := range projections {
		resources[i], targets[i] = projection.Resource, projection.Target
	}
	return countProjections(resources, targets, preposition)
}

// countProjections renders counts such as "29 skills to .agents/skills",
// grouped by resource kind and target directory in first-seen order.
func countProjections(resources []capabilitypack.ResourceIdentity, targets []string, preposition string) string {
	type group struct{ kind, dir string }
	counts := map[group]int{}
	var order []group
	for i, resource := range resources {
		key := group{resource.Kind, path.Dir(targets[i])}
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
	}
	parts := make([]string, 0, len(order))
	for _, key := range order {
		noun := key.kind
		if counts[key] != 1 {
			noun += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s %s %s", counts[key], noun, preposition, key.dir))
	}
	return strings.Join(parts, "; ")
}

func writeSummary(cmd *cobra.Command, b *strings.Builder) error {
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}
