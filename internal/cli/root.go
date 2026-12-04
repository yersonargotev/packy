package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/catalog/author"
	catalogstore "github.com/yersonargotev/packy/internal/catalog/store"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/packstatus"
	packyversion "github.com/yersonargotev/packy/internal/platform/version"
	"github.com/yersonargotev/packy/internal/platform/workstation"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/setuphealth"
)

// NewRootCommand constructs the Packy CLI command tree.
func NewRootCommand(opts app.Options) *cobra.Command {
	a := app.New(opts)
	runTUI := a.TUIRunner()
	if runTUI == nil {
		runTUI = RunTUI
	}

	root := &cobra.Command{
		Use:           "packy",
		Short:         "Packy is an installer and configurator for reviewed capability Packs",
		Long:          rootHelp,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       packyversion.Value,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !a.Terminal().InteractiveSession(cmd.InOrStdin(), cmd.OutOrStdout()) {
				return cmd.Help()
			}
			return runTUI(cmd.Context(), a, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}

	root.AddCommand(
		newVersionCommand(),
		newGetCommand(a),
		newPluginExportCommand(a),
		newInitCommand(a),
		newCatalogCommand(a),
		newDoctorCommand(a),
		newAuditCommand(a),
		newPackListCommand(a),
		newPackShowCommand(a),
		newSkillSearchCommand(a),
		newProjectVerifyCommand(a),
		newPackStatusCommand(a),
		newControlledCheckCommand(a),
		newPackInstallCommand(a),
		newPackUninstallCommand(a),
		newPackActivateCommand(a),
		newPackUpdateCommand(a),
		newPackDeactivateCommand(a),
	)
	classifyUsageErrors(root)
	commandHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd != root {
			commandHelp(cmd, args)
			return
		}
		writeRootHelp(cmd)
	})
	return root
}

const rootHelp = `Packy installs reviewed skill Packs in this Git repo (project) or for you in every project (global).

Common tasks (<surface>: claude|agents; <kind:id>: e.g. skill:deslop):
  packy init  # first run fetches the catalog; later runs are offline
  packy list  # then packy show <pack>, packy search <words>
  packy install <pack> --surface <surface> --yes  # this repo; one resource: add --resource <kind:id>
  packy update <pack> --project --surface <surface> --resource <kind:id> --yes  # set repo selection; repeat --resource per kept resource
  packy update <pack> --project --surface <surface> --force --yes  # restore edited repo files
  packy uninstall <pack> --yes  # remove from repo; --surface <surface> for one; --force drops edits
  packy activate <pack> --surface <surface> --yes  # on for me globally; accepts --resource
  packy deactivate <pack> --surface <surface> --yes  # off for me globally
  packy update <pack> --surface <surface> --force --yes  # restore edited global files
  packy uninstall <pack> --yes && packy deactivate <pack> --surface <surface> --yes  # remove everywhere
  packy export <pack> --surface <surface> --output <dir>  # standalone plugin
  packy status [<pack>] [--project]  # inspect; packy verify checks the repo contract

Project scope (install, uninstall, update --project) writes packy.json and packy.lock.json.
Global scope (activate, deactivate, update) writes under your home.
Without a terminal, changes need --yes. --dry-run previews. --json prints JSON.`

func writeRootHelp(root *cobra.Command) {
	var out strings.Builder
	out.WriteString(root.Long)
	out.WriteString("\n\nOther commands:\n")
	for _, command := range root.Commands() {
		name := command.Name()
		if !command.IsAvailableCommand() || name == "help" || name == "completion" || strings.Contains(root.Long, "packy "+name+" ") {
			continue
		}
		fmt.Fprintf(&out, "  %-8s %s\n", name, command.Short)
	}
	out.WriteString("Run packy <command> --help for every flag.\n")
	_, _ = io.WriteString(root.OutOrStdout(), out.String())
}

func newInitCommand(a app.App) *cobra.Command {
	var homeFlag string
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Select the official Catalog Snapshot; offline once one is selected",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := initializeCatalog(cmd.Context(), a, strings.TrimSpace(homeFlag))
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(packyInitReport{SchemaVersion: 1, Report: "packy-init", Repository: catalogstore.Official().Repository.String(), Result: result.outcome(), SnapshotID: result.SnapshotID})
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), result.summary())
			return err
		},
	}

	cmd.Flags().StringVar(&homeFlag, "home", "", "home directory used to store the official Catalog Snapshot")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit versioned packy-init JSON")
	return cmd
}

type packyInitReport struct {
	SchemaVersion int    `json:"schema_version"`
	Report        string `json:"report"`
	Repository    string `json:"repository"`
	Result        string `json:"result"`
	SnapshotID    string `json:"snapshot_id"`
}

// initialization is the outcome of packy init. Selected reports that init
// acquired and selected a Catalog Snapshot instead of keeping a verified one.
type initialization struct {
	SnapshotID string
	Selected   bool
}

func (i initialization) outcome() string {
	if i.Selected {
		return "selected"
	}
	return "unchanged"
}

func (i initialization) summary() string {
	if i.Selected {
		return "Packy is ready: selected official Catalog Snapshot " + i.SnapshotID
	}
	return "Packy is ready: official Catalog Snapshot " + i.SnapshotID + "; no changes (run packy catalog refresh to update)"
}

// initializeCatalog keeps a selected official Catalog Snapshot that passes its
// integrity check without contacting GitHub. Otherwise it acquires and selects
// the latest one, which also repairs a missing or damaged selection.
func initializeCatalog(ctx context.Context, a app.App, home string) (initialization, error) {
	snapshot, err := a.Workstation().Resolve(workstation.Options{Home: home})
	if err != nil {
		return initialization{}, err
	}
	store := a.CatalogStore(snapshot)
	official := catalogstore.Official().Repository
	if id, err := store.SelectedID(official); err == nil && id != "" {
		return initialization{SnapshotID: id}, nil
	}
	acquired, err := store.AcquireLatest(ctx, official)
	if err != nil {
		if failurecode.Of(err) == failurecode.Unclassified {
			err = failurecode.Wrap(failurecode.CatalogAcquisitionFailed, err)
		}
		return initialization{}, err
	}
	return initialization{SnapshotID: acquired.ID, Selected: true}, nil
}

func newCatalogCommand(a app.App) *cobra.Command {
	command := &cobra.Command{Use: "catalog", Short: "Manage registered Pack catalogs and author Catalog Projects", Args: cobra.NoArgs}
	command.AddCommand(newCatalogAddCommand(a), newCatalogRemoveCommand(a), newCatalogListCommand(a), newCatalogRefreshCommand(a), newCatalogRestoreCommand(a))
	command.AddCommand(newCatalogValidateCommand(a), newCatalogBuildCommand(a), newCatalogPublishCommand(), newCatalogCandidateCommand(a), newCatalogCreateCommand(a), newCatalogImportCommand(a), newCatalogUpstreamRefreshCommand(a))
	return command
}

func newCatalogUpstreamRefreshCommand(a app.App) *cobra.Command {
	var request author.RefreshRequest
	command := &cobra.Command{
		Use: "upstream-refresh <pack>", Short: "Refresh and reconcile resources from a selected upstream commit", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			request.PackID = args[0]
			request.Reconcile = func(diff author.AdaptationDiff) (bool, error) {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "adapted resource %s upstream changes:\n%s", diff.Resource, diff.Changes); err != nil {
					return false, err
				}
				if !a.Terminal().InteractiveSession(cmd.InOrStdin(), cmd.OutOrStdout()) {
					return false, nil
				}
				return a.Terminal().Approve(cmd.InOrStdin(), cmd.OutOrStdout(), "Confirm the maintained adaptation for "+diff.Resource+" reconciles these upstream changes and continue?")
			}
			originResolver, cleanup, err := a.CatalogOrigins()
			if err != nil {
				return err
			}
			defer cleanup()
			result, err := author.RefreshUpstream(cmd.Context(), request, originResolver)
			if err != nil {
				return err
			}
			label := "resources"
			if result.ExactCopies == 1 {
				label = "resource"
			}
			adaptationLabel := "resources"
			if result.Adaptations == 1 {
				adaptationLabel = "resource"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "refreshed %d exact-copy %s and reconciled %d adapted %s for %s@%s from %s@%s -> %s; validated Catalog Project packs=%d; publication not performed\n",
				result.ExactCopies, label, result.Adaptations, adaptationLabel, result.PackID, result.Version, result.Repository, result.OldCommit, result.Commit, result.Packs)
			return err
		},
	}
	flags := command.Flags()
	flags.StringVar(&request.ProjectRoot, "project", ".", "Catalog Project root")
	flags.StringVar(&request.Version, "version", "", "new Pack SemVer")
	flags.StringVar(&request.OriginID, "origin-id", "", "Pack-local upstream origin id")
	flags.StringVar(&request.Commit, "commit", "", "selected full upstream commit")
	for _, name := range []string{"version", "origin-id", "commit"} {
		_ = command.MarkFlagRequired(name)
	}
	return command
}

func newCatalogCreateCommand(a app.App) *cobra.Command {
	var request author.CreateRequest
	var surfaces []string
	command := &cobra.Command{
		Use: "create <pack>", Short: "Create a Pack from a supported Catalog Project template", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			request.PackID = args[0]
			request.Surfaces = surfaces
			originResolver, cleanup, err := a.CatalogOrigins()
			if err != nil {
				return err
			}
			defer cleanup()
			result, err := author.Create(cmd.Context(), request, originResolver)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "created %s@%s from template %s; validated Catalog Project packs=%d; publication not performed\n", result.PackID, result.Version, request.Template, result.Packs)
			return err
		},
	}
	command.Flags().StringVar(&request.ProjectRoot, "project", ".", "Catalog Project root")
	command.Flags().StringVar(&request.Template, "template", "", "supported Pack template (empty)")
	command.Flags().StringVar(&request.Version, "version", "", "initial Pack SemVer")
	command.Flags().StringVar(&request.Description, "description", "", "Pack description")
	command.Flags().StringSliceVar(&surfaces, "surface", nil, "supported CLI surface (repeatable)")
	_ = command.MarkFlagRequired("template")
	_ = command.MarkFlagRequired("version")
	_ = command.MarkFlagRequired("description")
	_ = command.MarkFlagRequired("surface")
	return command
}

func newCatalogImportCommand(a app.App) *cobra.Command {
	var request author.ImportRequest
	var hosts, notices, requires, conflicts []string
	command := &cobra.Command{
		Use: "import <pack>", Short: "Import one explicitly selected resource from an exact upstream commit", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			request.PackID = args[0]
			request.Hosts, request.Notices = hosts, notices
			request.Requires, request.Conflicts = requires, conflicts
			originResolver, cleanup, err := a.CatalogOrigins()
			if err != nil {
				return err
			}
			defer cleanup()
			result, err := author.Import(cmd.Context(), request, originResolver)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "imported %s from %s@%s as %s; validated Catalog Project packs=%d; publication not performed\n", result.Resource, result.Repository, result.Commit, result.Relationship, result.Packs)
			return err
		},
	}
	flags := command.Flags()
	flags.StringVar(&request.ProjectRoot, "project", ".", "Catalog Project root")
	flags.StringVar(&request.Version, "version", "", "new Pack SemVer")
	flags.StringVar(&request.Repository, "repository", "", "upstream owner/name repository")
	flags.StringVar(&request.Commit, "commit", "", "exact full upstream commit")
	flags.StringVar(&request.OriginID, "origin-id", "", "Pack-local upstream origin id")
	flags.StringVar(&request.OriginPath, "origin-path", "", "selected path within the upstream commit")
	flags.StringVar(&request.Destination, "destination", "", "explicit Pack-relative destination")
	flags.StringVar(&request.Relationship, "relationship", "", "exact-copy or adapted")
	flags.StringVar(&request.Kind, "kind", "", "resource kind (instruction, notice, or skill)")
	flags.StringVar(&request.ResourceID, "resource-id", "", "Pack-local resource id")
	flags.StringVar(&request.VariantSurface, "variant-surface", "", "import a reviewed body for one surface of an existing logical resource")
	flags.StringVar(&request.Description, "description", "", "resource description")
	flags.StringSliceVar(&hosts, "host", nil, "explicit CLI host for the resource (repeatable)")
	flags.StringSliceVar(&notices, "notice", nil, "notice resource identity (repeatable)")
	flags.StringSliceVar(&requires, "requires", nil, "resource dependency identity (repeatable)")
	flags.StringSliceVar(&conflicts, "conflict", nil, "resource conflict identity (repeatable)")
	flags.StringVar(&request.License, "license", "", "SPDX license for a notice resource")
	flags.StringVar(&request.Attribution, "attribution", "", "attribution for a notice resource")
	for _, name := range []string{"version", "repository", "commit", "origin-id", "origin-path", "destination", "relationship", "kind", "resource-id", "description"} {
		_ = command.MarkFlagRequired(name)
	}
	return command
}

func newDoctorCommand(a app.App) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check Packy setup without changing files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				report setuphealth.Report
				err    error
			)
			if diagnose := a.SetupHealthDiagnose(); diagnose != nil {
				report, err = diagnose()
			} else {
				report, err = diagnoseSetupHealth(cmd.Context(), a)
			}
			if err != nil {
				return err
			}
			if jsonOutput {
				if err := renderSetupHealthJSON(cmd.OutOrStdout(), report); err != nil {
					return err
				}
			} else if err := renderSetupHealthHuman(cmd.OutOrStdout(), report); err != nil {
				return err
			}
			return reportedWhen(jsonOutput, setupHealthError(report))
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	return cmd
}

func diagnoseSetupHealth(ctx context.Context, a app.App) (setuphealth.Report, error) {
	snapshot, err := a.Workstation().Resolve(workstation.Options{})
	if err != nil {
		return setuphealth.Report{}, err
	}
	store := a.Receipts(snapshot.PackyHome())
	intentObservation := lifecycle.ObserveActiveIntents(ctx, store)
	observation := setuphealth.Observation{}
	for _, surface := range intentObservation.FailedSurfaces {
		observation.FailedStateSurfaces = append(observation.FailedStateSurfaces, string(surface))
		if failure, ok := intentObservation.Failures[surface]; ok {
			if observation.StateFailures == nil {
				observation.StateFailures = map[string]string{}
			}
			observation.StateFailures[string(surface)] = failure
		}
	}
	if _, err := a.Sources(ctx, snapshot); err != nil {
		observation.CatalogFailure = err.Error()
		observation.ActivePacks = failedActivePackObservations(intentObservation.Intents)
		return setuphealth.Diagnose(snapshot.Home(), snapshot.ConfigurationHome(), observation), nil
	}
	if len(intentObservation.Intents) == 0 {
		return setuphealth.Diagnose(snapshot.Home(), snapshot.ConfigurationHome(), observation), nil
	}
	deps, err := a.PackStatus(ctx)
	if err != nil {
		observation.CatalogFailure = err.Error()
		observation.ActivePacks = failedActivePackObservations(intentObservation.Intents)
		return setuphealth.Diagnose(snapshot.Home(), snapshot.ConfigurationHome(), observation), nil
	}
	status, err := packstatus.ActiveStatus(ctx, deps)
	if err != nil {
		observation.CatalogFailure = err.Error()
		observation.ActivePacks = failedActivePackObservations(intentObservation.Intents)
		return setuphealth.Diagnose(snapshot.Home(), snapshot.ConfigurationHome(), observation), nil
	}
	for _, surface := range status.ObservationFailures {
		value := string(surface)
		if !slices.Contains(observation.FailedStateSurfaces, value) {
			observation.FailedStateSurfaces = append(observation.FailedStateSurfaces, value)
		}
	}
	observation.ActivePacks = make([]setuphealth.ActivePack, 0, len(status.Entries))
	for _, entry := range status.Entries {
		observation.ActivePacks = append(observation.ActivePacks, setuphealth.ActivePack{
			ID:                        entry.Pack.ID,
			Surface:                   string(entry.Surface),
			InspectionFailed:          entry.InspectionFailed,
			HistoricalEvidenceMessage: entry.HistoricalEvidence.Message,
			IntentVersion:             entry.Intent.Version, CatalogVersion: entry.Pack.Version,
			UpdateAvailable:         entry.UpdateAvailable,
			UpdateActionUnavailable: entry.UpdateAvailable && !entry.UpdateActionAvailable,
			ProjectionProblems:      entry.Projections.Missing + entry.Projections.Drifted + entry.Projections.Ambiguous + entry.Projections.Unmanaged,
			MissingRequirements:     len(entry.MissingRequirements),
			PendingHumanActions:     len(entry.PendingHumanActions),
			Conditions:              setupHealthConditions(entry.Conditions),
			ControlledCheckState:    string(entry.ControlledCheck.State), ControlledCheckResult: string(entry.ControlledCheck.Result), ControlledCheckObserved: entry.ControlledCheck.ObservedAt, ControlledCheckIdentity: entry.ControlledCheck.ValidityIdentity,
		})
	}
	return setuphealth.Diagnose(snapshot.Home(), snapshot.ConfigurationHome(), observation), nil
}

func setupHealthConditions(conditions []readiness.ReadinessCondition) []setuphealth.ReadinessCondition {
	result := make([]setuphealth.ReadinessCondition, 0, len(conditions))
	for _, condition := range conditions {
		result = append(result, setuphealth.ReadinessCondition{
			Type:      string(condition.Type),
			Dimension: string(condition.Dimension),
			Value:     string(condition.Value),
			Reason:    string(condition.Reason),
			Message:   condition.Message,
		})
	}
	return result
}

func failedActivePackObservations(intents []receipt.ActivationIntent) []setuphealth.ActivePack {
	result := make([]setuphealth.ActivePack, 0, len(intents))
	for _, intent := range intents {
		result = append(result, setuphealth.ActivePack{ID: intent.PackID, Surface: string(intent.Surface), InspectionFailed: true})
	}
	return result
}
