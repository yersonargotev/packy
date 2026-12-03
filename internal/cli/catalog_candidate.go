package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/catalogcandidate"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/filelock"
)

func newCatalogCandidateCommand(opts Options) *cobra.Command {
	var assetsRoot, workspaceRoot string
	command := &cobra.Command{
		Use:   "candidate --snapshot <assets-directory> --workspace <new-directory> -- <operation> [args...]",
		Short: "Exercise a local candidate in an isolated authoring workspace",
		Long:  "Exercise local snapshot assets without official publisher authority. Use list, show, get, export, install, verify, uninstall, update, activate, deactivate, or explicit snapshot transition. All lifecycle roots are disposable and owned by the workspace. Apply requires interactive approval or an explicit --yes after --; JSON and piped input are never consent. Host execution and personal project activation are unavailable.",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 0 || len(args) == 0 {
				return errors.New("candidate requires -- followed by a supported operation")
			}
			switch args[0] {
			case "list", "show", "get", "export", "install", "verify", "uninstall", "update", "activate", "deactivate", "transition":
				return nil
			default:
				return fmt.Errorf("unsupported candidate operation %q; use list, show, get, export, install, verify, uninstall, update, activate, deactivate, or transition", args[0])
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !filepath.IsAbs(workspaceRoot) {
				return errors.New("candidate workspace must be an explicit absolute path")
			}
			guard, err := filelock.Acquire(cmd.Context(), filepath.Dir(filepath.Clean(workspaceRoot)))
			if err != nil {
				return err
			}
			defer guard.Release()
			if args[0] == "transition" {
				return executeCandidateTransition(cmd, assetsRoot, workspaceRoot, args[1:])
			}
			open := catalogcandidate.Open
			if args[0] == "list" || args[0] == "show" || args[0] == "get" || args[0] == "export" {
				open = catalogcandidate.OpenAccess
			}
			workspace, err := open(cmd.Context(), assetsRoot, workspaceRoot)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Local authoring candidate: snapshot=%s archive_sha256=%s; not an official Catalog Publication; source/builder labels are unauthenticated; project=%s\n", workspace.Snapshot.ID, workspace.ArchiveSHA256, workspace.Project); err != nil {
				return err
			}
			isolated := opts
			isolated.Env = MapEnv{"HOME": workspace.Home, "XDG_CONFIG_HOME": workspace.ConfigurationHome}
			isolated.Getwd = func() (string, error) { return workspace.Project, nil }
			isolated.Runner = candidateRunner{}
			isolated.ClaudeRunner = claudeRunner{runner: isolated.Runner}
			isolated.ClaudeLookPath = claudecode.LookPath(isolated.Runner.LookPath)
			isolated.localCandidate = &workspace
			isolated.catalogRootOverride = ""
			resolver := newWorkstationResolver(isolated)
			root := &cobra.Command{Use: "candidate", SilenceUsage: true, SilenceErrors: true}
			activate, deactivate := newPackActivateCommand(isolated, resolver), newPackDeactivateCommand(isolated, resolver)
			for _, operation := range []*cobra.Command{activate, deactivate} {
				originalArgs := operation.Args
				operation.Args = func(cmd *cobra.Command, args []string) error {
					project, _ := cmd.Flags().GetBool("project")
					if project {
						return errors.New("personal project activation is unavailable in candidate workspaces")
					}
					return originalArgs(cmd, args)
				}
			}
			root.AddCommand(activate, deactivate)
			root.AddCommand(newGetCommand(isolated, resolver), newPluginExportCommand(isolated, resolver))
			root.AddCommand(newPackListCommand(isolated, resolver), newPackShowCommand(isolated, resolver), newPackInstallCommand(isolated, resolver), newProjectVerifyCommand(isolated.Getwd, isolated.Clock), newPackUninstallCommand(isolated, resolver), newPackUpdateCommand(isolated, resolver))
			root.SetIn(cmd.InOrStdin())
			root.SetOut(cmd.OutOrStdout())
			root.SetErr(cmd.ErrOrStderr())
			classifyUsageErrors(root)
			return execute(cmd.Context(), root, args, commandPath("", cmd))
		},
	}
	command.Flags().StringVar(&assetsRoot, "snapshot", "", "absolute directory containing catalog-snapshot.tar.gz and SHA256SUMS")
	command.Flags().StringVar(&workspaceRoot, "workspace", "", "absolute disposable workspace path (must not exist on first use)")
	_ = command.MarkFlagRequired("snapshot")
	_ = command.MarkFlagRequired("workspace")
	return command
}

type candidateTransitionReport struct {
	SchemaVersion         int                `json:"schema_version"`
	Report                string             `json:"report"`
	Result                string             `json:"result"`
	Provenance            string             `json:"provenance"`
	SnapshotID            string             `json:"snapshot_id,omitempty"`
	ArchiveSHA256         string             `json:"archive_sha256,omitempty"`
	PreviousArchiveSHA256 string             `json:"previous_archive_sha256,omitempty"`
	Error                 *failurecode.Error `json:"error,omitempty"`
}

func executeCandidateTransition(parent *cobra.Command, assetsRoot, workspaceRoot string, args []string) error {
	var expected string
	var jsonOutput bool
	failure := func(cmd *cobra.Command, code failurecode.Code, err error) error {
		err = classify(err, code)
		if jsonOutput {
			report := candidateTransitionReport{SchemaVersion: 1, Report: "catalog-candidate-transition", Result: "failed", Provenance: "local-candidate", Error: failureObject(err)}
			if writeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(report); writeErr != nil {
				return writeErr
			}
		}
		return reportedWhen(jsonOutput, err)
	}
	command := &cobra.Command{Use: "transition", Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, _ []string) error {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "Local authoring candidate transition: source/builder labels are unauthenticated; not an official Catalog Publication"); err != nil {
			return failure(cmd, failurecode.TransitionFailed, err)
		}
		_, err := catalogcandidate.Transition(cmd.Context(), assetsRoot, workspaceRoot, expected, func(workspace catalogcandidate.Workspace) error {
			report := candidateTransitionReport{SchemaVersion: 1, Report: "catalog-candidate-transition", Result: "transitioned", Provenance: "local-candidate", SnapshotID: workspace.Snapshot.ID, ArchiveSHA256: workspace.ArchiveSHA256, PreviousArchiveSHA256: expected}
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Local authoring candidate transitioned: snapshot=%s archive_sha256=%s; not an official Catalog Publication\n", report.SnapshotID, report.ArchiveSHA256)
			return err
		})
		if err != nil {
			return failure(cmd, failurecode.TransitionFailed, err)
		}
		return nil
	}}
	command.Flags().StringVar(&expected, "expect-archive-sha256", "", "observed current candidate archive digest")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Emit stable versioned JSON")
	command.SetIn(parent.InOrStdin())
	command.SetOut(parent.OutOrStdout())
	command.SetErr(parent.ErrOrStderr())
	classifyUsageErrors(command)
	return execute(parent.Context(), command, args, commandPath("", parent)+" transition")
}

type candidateRunner struct{}

func (candidateRunner) LookPath(name string) (string, error) {
	return "", fmt.Errorf("host executable %q is unavailable in candidate workspaces", name)
}

func (candidateRunner) Run(context.Context, string, ...string) error {
	return errors.New("host execution is unavailable in candidate workspaces")
}
