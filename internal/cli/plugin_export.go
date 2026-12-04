package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/workstation"
)

type pluginExportReport struct {
	SchemaVersion int    `json:"schema_version"`
	Report        string `json:"report"`
	Result        string `json:"result"`
	*capabilitypack.PluginExportResult
	Error *failurecode.Error `json:"error,omitempty"`
}

func newPluginExportCommand(opts Options, resolver *workstation.Resolver) *cobra.Command {
	var surface, snapshotID, output string
	var skills []string
	var jsonOutput bool
	failure := func(cmd *cobra.Command, code failurecode.Code, err error) error {
		err = classify(err, code)
		if jsonOutput {
			if writeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(pluginExportReport{SchemaVersion: 1, Report: "plugin-export", Result: "failed", Error: failureObject(err)}); writeErr != nil {
				return writeErr
			}
		}
		return reportedWhen(jsonOutput, err)
	}
	command := &cobra.Command{Use: "export <pack>", Short: "Export reviewed skills as a standalone local plugin", Long: "Export one reviewed Pack as an Agent Plugins package with --surface agents or a Claude plugin with --surface claude. By default exports every skill whose complete native dependency closure is reviewed for the format, and reports each other skill with its exclusion reason; fails before writing when no skill is exportable. --skill selects logical skill IDs and their complete native dependency closure, and fails when that closure is not exportable. Uses the selected or explicitly retained local Catalog Snapshot without acquisition, installation, registration, or content execution. The output must be a new or empty directory whose parent already exists. Native clients own plugin installation and enablement; declared prerequisites are not verified.", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if surface != "agents" && surface != "claude" {
			return failure(cmd, failurecode.InvalidArguments, fmt.Errorf("--surface must be agents or claude"))
		}
		if output == "" {
			return failure(cmd, failurecode.InvalidArguments, fmt.Errorf("--output must name a new or empty directory"))
		}
		for _, skill := range skills {
			if skill == "" {
				return failure(cmd, failurecode.InvalidArguments, fmt.Errorf("--skill must name a logical skill ID"))
			}
		}
		station, err := resolver.Resolve(workstation.Options{})
		if err != nil {
			return failure(cmd, failurecode.CatalogUnavailable, err)
		}
		var root string
		var identity capabilitypack.CatalogRef
		if opts.localCandidate != nil {
			identity, err = snapshotCatalogRef(opts.localCandidate.Snapshot)
			if snapshotID != "" {
				identity.Commit = snapshotID
			}
			if err == nil {
				root, err = opts.localCandidate.Resolve(cmd.Context(), identity.Commit)
			}
		} else {
			root, identity, err = packSnapshot(catalogstore.New(catalogstore.DefaultDataRoot(station.Home()), nil, opts.Clock), args[0], snapshotID)
		}
		if err != nil {
			if errors.Is(err, catalogstore.ErrEarlierLayout) || errors.Is(err, catalogstore.ErrAmbiguousPack) {
				return failure(cmd, failurecode.CatalogUnavailable, err)
			}
			if snapshotID != "" {
				return failure(cmd, failurecode.SnapshotUnavailable, fmt.Errorf("required retained snapshot %s is unavailable, and a newer revision does not substitute for it: %w", snapshotID, err))
			}
			return failure(cmd, failurecode.CatalogUnavailable, fmt.Errorf("local Catalog Snapshot unavailable; run `packy init` or `packy catalog refresh` to acquire it explicitly: %w", err))
		}
		destination := output
		if !filepath.IsAbs(destination) {
			directory, err := opts.Getwd()
			if err != nil {
				return failure(cmd, failurecode.ExportFailed, err)
			}
			destination = filepath.Join(directory, destination)
		}
		// Keep Packy-managed inputs/state and native client content outside caller output.
		protected := []string{root, catalogstore.DefaultDataRoot(station.Home()), station.PackyHome()}
		protected = append(protected, pluginClientContentDirectories(station.Home())...)
		directory, wdErr := opts.Getwd()
		if wdErr != nil {
			return failure(cmd, failurecode.ExportFailed, wdErr)
		}
		protected = append(protected, pluginClientContentDirectories(directory)...)
		if opts.localCandidate != nil {
			protected = append(protected, filepath.Dir(opts.localCandidate.Home))
		}
		for _, boundary := range protected {
			if err := checkPluginOutputBoundary(destination, boundary); err != nil {
				return failure(cmd, failurecode.ExportFailed, err)
			}
		}
		result, err := capabilitypack.ExportPlugin(cmd.Context(), root, identity, args[0], capabilitypack.Surface(surface), skills, destination)
		if err != nil {
			return failure(cmd, failurecode.ExportFailed, err)
		}
		if jsonOutput {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(pluginExportReport{SchemaVersion: 1, Report: "plugin-export", Result: "exported", PluginExportResult: &result})
		}
		excluded := make([]string, len(result.ExcludedSkills))
		for i, exclusion := range result.ExcludedSkills {
			excluded[i] = exclusion.Describe(result.Surface, result.Format)
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Exported %s@%s as %s (%s)\nCatalog Snapshot: %s\nOutput directory: %s\n%s%sContent SHA256: %s\n%sPackage generated; installation and enablement belong to the consuming client.\n", result.PackID, result.PackVersion, result.PluginName, result.Format, result.SnapshotID, result.OutputDirectory, pluginExportList("Selected skills", result.SelectedSkills), pluginExportList("Excluded skills", excluded), result.ContentSHA256, pluginExportList("Declared prerequisites (not verified)", result.Prerequisites))
		return err
	}}
	command.Flags().StringVar(&surface, "surface", "", "explicit projection convention: agents (Agent Plugins) or claude (Claude plugin)")
	command.Flags().StringVar(&snapshotID, "snapshot", "", "reuse this exact retained Catalog Snapshot")
	command.Flags().StringVar(&output, "output", "", "caller-selected new or empty output directory")
	command.Flags().StringSliceVar(&skills, "skill", nil, "logical skill IDs to export (repeat or comma-separate; default: all eligible)")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Emit versioned plugin-export JSON")
	_ = command.MarkFlagRequired("surface")
	_ = command.MarkFlagRequired("output")
	return command
}

func pluginExportList(label string, items []string) string {
	if len(items) == 0 {
		return label + ": none\n"
	}
	return label + ":\n  - " + strings.Join(items, "\n  - ") + "\n"
}

func checkPluginOutputBoundary(output, boundary string) error {
	canonical := func(value string) string {
		absolute, err := filepath.Abs(value)
		if err != nil {
			return filepath.Clean(value)
		}
		suffix := []string{}
		for {
			resolved, err := filepath.EvalSymlinks(absolute)
			if err == nil {
				for i := len(suffix) - 1; i >= 0; i-- {
					resolved = filepath.Join(resolved, suffix[i])
				}
				return resolved
			}
			if !os.IsNotExist(err) || filepath.Dir(absolute) == absolute {
				return absolute
			}
			suffix = append(suffix, filepath.Base(absolute))
			absolute = filepath.Dir(absolute)
		}
	}
	output, boundary = canonical(output), canonical(boundary)
	contains := func(root, target string) bool {
		relative, err := filepath.Rel(root, target)
		return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
	}
	if contains(boundary, output) || contains(output, boundary) {
		return fmt.Errorf("export output must be separate from managed input and client state %s", boundary)
	}
	return nil
}

// Obtain convention roots from their owners instead of duplicating host layouts.
func pluginClientContentDirectories(root string) []string {
	return []string{filepath.Dir(skilllayout.NewGlobalLayout(root).Root()), claudecode.NewCanonicalLayout(root).ConfigDir, filepath.Dir(agents.NewCanonicalLayout(root).RolesDir())}
}
