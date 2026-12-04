package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/skillaccess"
	"github.com/yersonargotev/packy/internal/workstation"
)

type skillAccessReport struct {
	SchemaVersion int    `json:"schema_version"`
	Report        string `json:"report"`
	Outcome       string `json:"result"`
	*skillaccess.Result
	Error *failurecode.Error `json:"error,omitempty"`
}

func newGetCommand(opts Options, resolver *workstation.Resolver) *cobra.Command {
	get := &cobra.Command{Use: "get", Short: "Obtain reviewed resources without installation"}
	var surface, snapshotID string
	var jsonOutput bool
	failure := func(cmd *cobra.Command, code failurecode.Code, err error) error {
		err = classify(err, code)
		if jsonOutput {
			if writeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(skillAccessReport{SchemaVersion: 1, Report: "skill-access", Outcome: "failed", Error: failureObject(err)}); writeErr != nil {
				return writeErr
			}
		}
		return reportedWhen(jsonOutput, err)
	}
	skill := &cobra.Command{
		Use: "skill <pack>:<skill>", Short: "Prepare one reviewed skill from the local Catalog Snapshot",
		Long: "Prepare a reviewed standalone skill tree for an explicit host, without installing or executing it. Uses local retained data only. Read the returned entry document, check prerequisites, and follow its procedure and approvals. Keep the target project and writable scratch/output separate from these immutable resource locations.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host := capabilitypack.Surface(surface)
			if err := skillaccess.ValidateRequest(args[0], host); err != nil {
				return failure(cmd, failurecode.InvalidArguments, err)
			}
			station, err := resolver.Resolve(workstation.Options{})
			if err != nil {
				return failure(cmd, failurecode.CatalogUnavailable, err)
			}
			dataRoot := catalogstore.DefaultDataRoot(station.Home())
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
				packID, _, _ := strings.Cut(args[0], ":")
				root, identity, err = packSnapshot(catalogstore.New(dataRoot, nil, opts.Clock), packID, snapshotID)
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
			result, err := skillaccess.Prepare(cmd.Context(), root, identity, dataRoot, args[0], host)
			if err != nil {
				return failure(cmd, failurecode.PreparationFailed, err)
			}
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(skillAccessReport{SchemaVersion: 1, Report: "skill-access", Outcome: "prepared", Result: &result})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Prepared skill %s (Pack %s, surface %s)\nCatalog Snapshot: %s\nEntry document: %s\nResource root: %s\nKnown prerequisites (not verified): %v\nResources only: no native registration or workflow execution. Check prerequisites and follow the skill's procedure and approvals; use separate target and writable scratch/output locations.\n", result.QualifiedSkill, result.PackVersion, result.Surface, result.SnapshotID, result.EntryDocument, result.ResourceRoot, result.Prerequisites)
			if err != nil {
				return err
			}
			for _, dependency := range result.Dependencies {
				if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Dependency: %s (Pack %s, surface %s, snapshot %s)\n  Entry document: %s\n  Resource root: %s\n  Known prerequisites (not verified): %v\n", dependency.QualifiedSkill, dependency.PackVersion, dependency.Surface, dependency.SnapshotID, dependency.EntryDocument, dependency.ResourceRoot, dependency.Prerequisites); err != nil {
					return err
				}
			}
			return nil
		},
	}
	skill.Flags().StringVar(&surface, "surface", "", "explicit projection convention: agents or claude")
	skill.Flags().StringVar(&snapshotID, "snapshot", "", "reuse this exact retained Catalog Snapshot instead of the selected revision")
	skill.Flags().BoolVar(&jsonOutput, "json", false, "Emit versioned skill-access JSON")
	get.AddCommand(skill)
	return get
}
