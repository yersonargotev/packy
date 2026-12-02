package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/capabilitypack"
)

const packShowJSONSchemaVersion = 8

func sortedStrings(values []string) []string {
	result := append([]string{}, values...)
	sort.Strings(result)
	return result
}

type packShowCatalogIdentityJSON struct {
	PackID        string `json:"pack_id"`
	Version       string `json:"version"`
	SchemaVersion int    `json:"schema_version"`
	Limitation    string `json:"limitation"`
}

type packShowIntentJSON struct {
	State    string                        `json:"state"`
	Active   *bool                         `json:"active"`
	Version  string                        `json:"version,omitempty"`
	Revision *int                          `json:"revision"`
	Aliases  []capabilitypack.SurfaceAlias `json:"aliases"`
}

type packShowLifecycleAvailabilityJSON struct {
	FreshActivationAvailable bool `json:"fresh_activation_available"`
	CatalogUpdateAvailable   bool `json:"catalog_update_available"`
	LifecycleVerbsAvailable  bool `json:"lifecycle_verbs_available"`
	AutomaticDowngrade       bool `json:"automatic_downgrade"`
}

type packShowSurfaceJSON struct {
	Surface         capabilitypack.Surface           `json:"surface"`
	CatalogIdentity packShowCatalogIdentityJSON      `json:"catalog_identity"`
	Contract        capabilitypack.LifecycleContract `json:"contract"`
	Intent          packShowIntentJSON               `json:"intent"`
}

type packShowRequirementsJSON struct {
	Tools []string `json:"tools"`
}

type packShowJSON struct {
	SchemaVersion         int                                  `json:"schema_version"`
	Report                string                               `json:"report"`
	CatalogState          string                               `json:"catalog_state"`
	Catalog               *capabilitypack.CatalogDisclosure    `json:"catalog,omitempty"`
	ID                    string                               `json:"id"`
	Version               string                               `json:"version"`
	Description           string                               `json:"description"`
	CatalogIdentity       packShowCatalogIdentityJSON          `json:"catalog_identity"`
	Surfaces              []capabilitypack.Surface             `json:"surfaces"`
	Requires              packShowRequirementsJSON             `json:"requires"`
	ResourceCounts        capabilitypack.ResourceCounts        `json:"resource_counts"`
	ResourceInventory     []capabilitypack.DescriptiveResource `json:"resource_inventory"`
	LifecycleAvailability packShowLifecycleAvailabilityJSON    `json:"lifecycle_availability"`
	SurfaceContracts      []packShowSurfaceJSON                `json:"surface_contracts"`
	ResourceGraph         capabilitypack.ResourceGraph         `json:"resource_graph"`
}

func packShowDocument(report capabilitypack.ShowReport) packShowJSON {
	pack := report.Detail.Pack
	surfaces := append([]capabilitypack.Surface(nil), report.Detail.Pack.Surfaces...)
	contracts := make([]packShowSurfaceJSON, 0, len(report.Surfaces))
	for _, surface := range report.Surfaces {
		contracts = append(contracts, packShowSurfaceJSON{
			Surface: surface.Surface,
			CatalogIdentity: packShowCatalogIdentityJSON{
				PackID: surface.CatalogIdentity.PackID, Version: surface.CatalogIdentity.Version,
				SchemaVersion: surface.CatalogIdentity.SchemaVersion, Limitation: surface.CatalogIdentity.Limitation,
			},
			Contract: surface.Contract, Intent: packShowIntentDocument(surface.Intent),
		})
	}
	return packShowJSON{
		SchemaVersion: packShowJSONSchemaVersion, Report: "pack-show", CatalogState: report.CatalogState, Catalog: report.Catalog,
		ID: pack.ID, Version: pack.Version, Description: pack.Description,
		CatalogIdentity: packShowCatalogIdentityJSON{
			PackID: report.CatalogIdentity.PackID, Version: report.CatalogIdentity.Version,
			SchemaVersion: report.CatalogIdentity.SchemaVersion, Limitation: report.CatalogIdentity.Limitation,
		},
		Surfaces: surfaces,
		Requires: packShowRequirementsJSON{
			Tools: sortedStrings(pack.Requires.Tools),
		},
		ResourceCounts:    report.ResourceCounts,
		ResourceInventory: report.ResourceInventory,
		LifecycleAvailability: packShowLifecycleAvailabilityJSON{
			FreshActivationAvailable: report.LifecycleAvailability.FreshActivationAvailable,
			CatalogUpdateAvailable:   report.LifecycleAvailability.CatalogUpdateAvailable,
			LifecycleVerbsAvailable:  report.LifecycleAvailability.LifecycleVerbsAvailable,
			AutomaticDowngrade:       report.LifecycleAvailability.AutomaticDowngrade,
		},
		SurfaceContracts: contracts,
		ResourceGraph:    report.ResourceGraph,
	}
}

func packShowIntentDocument(intent capabilitypack.ShowIntent) packShowIntentJSON {
	result := packShowIntentJSON{State: "absent", Aliases: append([]capabilitypack.SurfaceAlias{}, intent.Aliases...)}
	if intent.Present {
		active, revision := intent.Active, intent.Revision
		result.State, result.Active, result.Version, result.Revision = "known", &active, intent.Version, &revision
	}
	return result
}

func renderPackShowJSON(w io.Writer, report capabilitypack.ShowReport) error {
	return json.NewEncoder(w).Encode(packShowDocument(report))
}

func renderPackShowHuman(w io.Writer, report capabilitypack.ShowReport, verbose bool) error {
	if verbose {
		return renderPackShowVerbose(w, report)
	}
	return renderPackShowSummary(w, report)
}

type packShowRoot struct {
	resource    capabilitypack.ResourceIdentity
	description string
	surfaces    []capabilitypack.Surface
}

// packShowRoots returns the resources that --resource can select on at least
// one current surface, in inventory order, with the surfaces that accept each.
func packShowRoots(report capabilitypack.ShowReport) []packShowRoot {
	supported := report.Detail.Pack.Surfaces
	surfaces := make(map[string][]capabilitypack.Surface)
	for _, surface := range report.Surfaces {
		if !slices.Contains(supported, surface.Surface) {
			continue
		}
		for _, root := range surface.Contract.SelectionValidity.Roots {
			if root.Available {
				surfaces[root.Resource.String()] = append(surfaces[root.Resource.String()], surface.Surface)
			}
		}
	}
	roots := make([]packShowRoot, 0, len(surfaces))
	for _, resource := range report.ResourceInventory {
		if available := surfaces[resource.Resource.String()]; len(available) > 0 {
			description, _, _ := strings.Cut(strings.TrimSpace(resource.Description), "\n")
			roots = append(roots, packShowRoot{resource: resource.Resource, description: description, surfaces: available})
		}
	}
	return roots
}

func renderPackShowSummary(w io.Writer, report capabilitypack.ShowReport) error {
	pack := report.Detail.Pack
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", pack.ID, pack.Version)
	if report.CatalogState != "current" {
		fmt.Fprintf(&b, "Catalog state: %s\n", report.CatalogState)
	}
	if err := writeCatalogDisclosure(&b, report.Catalog); err != nil {
		return err
	}
	fmt.Fprintf(&b, "Description: %s\nSurfaces: %s\n", pack.Description, joinSurfaces(pack.Surfaces))
	if len(pack.Requires.Tools) > 0 {
		fmt.Fprintf(&b, "Requires global tools: %s\n", strings.Join(sortedStrings(pack.Requires.Tools), ", "))
	}
	roots := packShowRoots(report)
	if len(roots) == 0 {
		b.WriteString("Resources: none selectable with --resource\n")
	} else {
		b.WriteString("Resources (select with --resource):\n")
	}
	for _, root := range roots {
		fmt.Fprintf(&b, "  %s  %s", root.resource, root.description)
		if len(root.surfaces) < len(pack.Surfaces) {
			fmt.Fprintf(&b, " (%s only)", joinSurfaces(root.surfaces))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "More: packy show %s --verbose for surface contracts, dependencies, and notices\n", pack.ID)
	if example, ok := packShowExampleRoot(roots); ok && report.LifecycleAvailability.FreshActivationAvailable {
		fmt.Fprintf(&b, "Activate: packy activate %s --surface %s --resource %s --yes (--dry-run instead of --yes previews)\n",
			pack.ID, example.surfaces[0], example.resource)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func packShowExampleRoot(roots []packShowRoot) (packShowRoot, bool) {
	for _, root := range roots {
		if root.resource.Kind == "skill" {
			return root, true
		}
	}
	if len(roots) == 0 {
		return packShowRoot{}, false
	}
	return roots[0], true
}

func renderPackShowVerbose(w io.Writer, report capabilitypack.ShowReport) error {
	document := packShowDocument(report)
	decision := report.DecisionSummary()
	if _, err := fmt.Fprintf(w,
		"Decision summary:\nWhat will change: %s\nImportant risks / prerequisites: %s\nNext command: %s\n",
		decision.WhatWillChange, joinOrNoneReported(decision.Risks), decision.NextCommand,
	); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w,
		"%s %s\nCatalog state: %s\nDescription: %s\nCatalog identity: pack=%s version=%s schema=%d\nCatalog authority: %s\nSupported CLI surfaces: %s\nRequires global tools: %s\nResources: %d skill, %d instruction, %d agent, %d asset, %d notice\nLifecycle availability: fresh_activation=%s catalog_update=%s lifecycle_verbs=%s automatic_downgrade=%s\n",
		document.ID, document.Version, document.CatalogState, document.Description,
		document.CatalogIdentity.PackID, document.CatalogIdentity.Version, document.CatalogIdentity.SchemaVersion,
		document.CatalogIdentity.Limitation, joinSurfaces(document.Surfaces), joinOrNone(document.Requires.Tools),
		document.ResourceCounts.Skills, document.ResourceCounts.Instructions,
		document.ResourceCounts.Agents,
		document.ResourceCounts.Assets, document.ResourceCounts.Notices,
		yesNo(document.LifecycleAvailability.FreshActivationAvailable), yesNo(document.LifecycleAvailability.CatalogUpdateAvailable),
		yesNo(document.LifecycleAvailability.LifecycleVerbsAvailable), yesNo(document.LifecycleAvailability.AutomaticDowngrade),
	); err != nil {
		return err
	}
	if err := writeCatalogDisclosure(w, document.Catalog); err != nil {
		return err
	}
	for _, resource := range report.ResourceInventory {
		if _, err := fmt.Fprintf(w, "Resource: %s — %s; role=%s dependencies=%s notices=%s\n",
			resource.Resource, resource.Description, resource.Role,
			renderIdentityChain(resource.Dependencies), renderIdentityChain(resource.Notices)); err != nil {
			return err
		}
	}
	for _, surface := range report.Surfaces {
		if _, err := fmt.Fprintf(w, "Surface contract: %s (pack=%s version=%s schema=%d)\n", surface.Surface, surface.CatalogIdentity.PackID, surface.CatalogIdentity.Version, surface.CatalogIdentity.SchemaVersion); err != nil {
			return err
		}
		if err := renderPackShowContract(w, surface.Contract); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "Surface intent: %s\n", renderPackShowIntent(surface.Intent)); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "Intent aliases: %s\n", renderShowAliases(surface.Intent.Aliases)); err != nil {
			return err
		}
	}
	return nil
}

func joinOrNoneReported(values []string) string {
	if len(values) == 0 {
		return "none reported"
	}
	return strings.Join(values, "; ")
}

func renderPackShowContract(w io.Writer, contract capabilitypack.LifecycleContract) error {
	if err := renderResourceDefinitions(w, contract.ResourceDefinitions); err != nil {
		return err
	}
	if contract.CompatibilityObserved {
		if _, err := fmt.Fprintf(w, "Compatibility: %s\n", contract.Compatibility); err != nil {
			return err
		}
	}
	counts := contract.Counts
	if _, err := fmt.Fprintf(w,
		"Logical resources: %d skill, %d instruction, %d agent, %d asset, %d notice\nDependency closure: %s\n",
		counts.Skills, counts.Instructions, counts.Agents,
		counts.Assets, counts.Notices, joinFacts(contract.DependencyClosure),
	); err != nil {
		return err
	}
	for _, binding := range contract.Bindings {
		mode := binding.Mode
		if binding.Degradation != "" {
			mode += " (" + binding.Degradation + ")"
		}
		if _, err := fmt.Fprintf(w, "Binding: %s:%s -> %s [%s]; projection=%s name=%s sharing=%s\n",
			binding.Kind, binding.ID, binding.Invocation, mode, binding.Projection, binding.Name, binding.Sharing); err != nil {
			return err
		}
		if projection := binding.ClientProjection; projection != nil {
			if _, err := fmt.Fprintf(w, "Custom-agent projection: %s:%s client=%s scopes=%s\n", binding.Kind, binding.ID, projection.Client, strings.Join(projection.Scopes, ", ")); err != nil {
				return err
			}
		}
	}
	for _, exclusion := range contract.Exclusions {
		if _, err := fmt.Fprintf(w,
			"Exclusion: %s — %s; resource_kind=%s surface=%s mode=%s code=%s\n",
			exclusion.ID, exclusion.Reason, factOrNone(exclusion.ResourceKind), factOrNone(string(exclusion.Surface)),
			factOrNone(exclusion.Mode), factOrNone(exclusion.Code),
		); err != nil {
			return err
		}
	}
	for _, mode := range contract.OptionalModes {
		if _, err := fmt.Fprintf(w, "Optional mode: %s — %s; fallback=%s\n", mode.ID, strings.Join(mode.Authorities, ", "), mode.Fallback); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w, "All selection: available=%s\n", yesNo(contract.SelectionValidity.All.Available)); err != nil {
		return err
	}
	for _, exclusion := range contract.SelectionValidity.All.OptionalExclusions {
		if err := renderSelectionValidityReason(w, "Optional exclusion", exclusion); err != nil {
			return err
		}
	}
	for _, reason := range contract.SelectionValidity.All.Reasons {
		if err := renderSelectionValidityReason(w, "All unavailable", reason); err != nil {
			return err
		}
	}
	for _, root := range contract.SelectionValidity.Roots {
		if _, err := fmt.Fprintf(w, "Root selection: resource=%s available=%s\n", root.Resource, yesNo(root.Available)); err != nil {
			return err
		}
		for _, reason := range root.Reasons {
			if err := renderSelectionValidityReason(w, "Root unavailable", reason); err != nil {
				return err
			}
		}
	}
	if _, err := fmt.Fprintf(w, "Invocation-time prompt authority: %s\nContract aliases: %s\n%s\n",
		joinFacts(contract.PromptAuthorities), renderShowAliases(contract.Aliases), contract.AuthorityDisclosure); err != nil {
		return err
	}
	return nil
}

func renderSelectionValidityReason(w io.Writer, label string, reason capabilitypack.SelectionValidityReason) error {
	conflict := ""
	if reason.ConflictingResource != "" {
		conflict = fmt.Sprintf(" conflicts_with=%s conflicting_role=%s conflicting_chain=%s",
			reason.ConflictingResource, reason.ConflictingRole, renderIdentityChain(reason.ConflictingDependencyChain))
	}
	_, err := fmt.Fprintf(w,
		"%s: code=%s resource=%s role=%s chain=%s surface=%s%s detail=%s remediation=%s\n",
		label, reason.Code, reason.Resource, reason.Role, renderIdentityChain(reason.DependencyChain),
		reason.Surface, conflict, reason.Detail, reason.Remediation,
	)
	return err
}

func renderPackShowIntent(intent capabilitypack.ShowIntent) string {
	if !intent.Present {
		return "absent"
	}
	return fmt.Sprintf("known active=%s version=%s revision=%d", yesNo(intent.Active), intent.Version, intent.Revision)
}

func renderShowAliases(aliases []capabilitypack.SurfaceAlias) string {
	if len(aliases) == 0 {
		return "none"
	}
	result := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		result = append(result, alias.Kind+":"+alias.ID+"="+alias.Name)
	}
	return strings.Join(result, ", ")
}

func renderResourceDefinitions(w io.Writer, definitions []capabilitypack.ResourceDefinition) error {
	for _, definition := range definitions {
		if _, err := fmt.Fprintf(w, "Definition: %s\n", definition.Summary()); err != nil {
			return err
		}
	}
	return nil
}
