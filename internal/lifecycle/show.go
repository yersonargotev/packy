package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

const packCatalogAuthority = "The selected or retained immutable Catalog Snapshot is the Pack content and provenance authority."

// PackCatalogIdentity is the stable runtime identity sealed by the immutable
// selected or retained Catalog Snapshot.
type PackCatalogIdentity struct {
	PackID        string `json:"pack_id"`
	Version       string `json:"version"`
	SchemaVersion int    `json:"schema_version"`
	Limitation    string `json:"limitation"`
}

// ShowIntent reports the durable surface-local intent without observing a
// host. Present distinguishes no record from an inactive record.
type ShowIntent struct {
	Present  bool
	Active   bool
	Version  string
	Revision int
	Aliases  []receipt.SurfaceAlias
}

// ShowSurfaceReport contains the deterministic portable contract and durable
// intent facts for one supported surface.
type ShowSurfaceReport struct {
	Surface         pack.Surface
	CatalogIdentity PackCatalogIdentity
	Contract        LifecycleContract
	Intent          ShowIntent
}

// ShowReport is the detached domain result used by pack show renderers.
type ShowReport struct {
	CatalogState          string
	Catalog               *pack.CatalogDisclosure
	Detail                pack.CatalogDetail
	CatalogIdentity       PackCatalogIdentity
	ResourceCounts        pack.ResourceCounts
	ResourceInventory     []pack.DescriptiveResource
	ResourceGraph         pack.ResourceGraph
	LifecycleAvailability ShowLifecycleAvailability
	Surfaces              []ShowSurfaceReport
}

// ShowDecisionSummary is the owner-provided human decision that renderers place
// before the complete portable contract.
type ShowDecisionSummary struct {
	WhatWillChange string
	Risks          []string
	NextCommand    string
}

// DecisionSummary derives inspection guidance from the same catalog, intent,
// and selection-validity facts that own lifecycle policy.
func (report ShowReport) DecisionSummary() ShowDecisionSummary {
	p := report.Detail.Pack
	risks := make([]string, 0)
	requiresTools := append([]string(nil), p.Requires.Tools...)
	sort.Strings(requiresTools)
	if len(requiresTools) > 0 {
		risks = append(risks, "requires global tools "+strings.Join(requiresTools, ", "))
	}
	for _, surface := range report.Surfaces {
		if surface.Contract.SelectionValidity.All.Available {
			continue
		}
		if len(surface.Contract.SelectionValidity.All.Reasons) == 0 {
			risks = append(risks, fmt.Sprintf("%s all-resource selection is unavailable", surface.Surface))
			continue
		}
		for _, reason := range surface.Contract.SelectionValidity.All.Reasons {
			risks = append(risks, fmt.Sprintf(
				"%s all-resource selection is unavailable: %s; remediation: %s",
				surface.Surface, reason.Detail, reason.Remediation,
			))
		}
	}

	changes := make([]string, 0, len(report.Surfaces))
	for _, surface := range report.Surfaces {
		intent := surface.Intent
		switch {
		case intent.Present && intent.Active && intent.Version != p.Version && report.LifecycleAvailability.CatalogUpdateAvailable && slices.Contains(p.Surfaces, surface.Surface):
			changes = append(changes, fmt.Sprintf("update %s from %s to %s", surface.Surface, intent.Version, p.Version))
		case intent.Present && intent.Active:
			changes = append(changes, fmt.Sprintf("keep %s at %s", surface.Surface, intent.Version))
		case intent.Present && report.LifecycleAvailability.FreshActivationAvailable && slices.Contains(p.Surfaces, surface.Surface) && surface.Contract.SelectionValidity.All.Available:
			changes = append(changes, fmt.Sprintf("activate inactive %s intent at %s", surface.Surface, intent.Version))
		case intent.Present:
			changes = append(changes, fmt.Sprintf("no activation is available for inactive %s intent", surface.Surface))
		}
	}
	if len(changes) == 0 {
		available := make([]pack.Surface, 0, len(report.Surfaces))
		for _, surface := range report.Surfaces {
			if report.LifecycleAvailability.FreshActivationAvailable && slices.Contains(p.Surfaces, surface.Surface) && surface.Contract.SelectionValidity.All.Available {
				available = append(available, surface.Surface)
			}
		}
		if len(available) == 0 {
			changes = append(changes, fmt.Sprintf(
				"no compatible surface is available for %d catalog resources",
				showResourceTotal(report.ResourceCounts),
			))
		} else {
			changes = append(changes, fmt.Sprintf(
				"activation would manage %d catalog resources across %s",
				showResourceTotal(report.ResourceCounts), joinShowSurfaces(available),
			))
		}
	}

	nextCommand := "packy list"
	for _, surface := range report.Surfaces {
		if surface.Intent.Present && surface.Intent.Active &&
			surface.Intent.Version != p.Version && report.LifecycleAvailability.CatalogUpdateAvailable && slices.Contains(p.Surfaces, surface.Surface) {
			nextCommand = fmt.Sprintf("packy update %s --surface %s --dry-run", p.ID, surface.Surface)
			return ShowDecisionSummary{WhatWillChange: strings.Join(changes, "; "), Risks: risks, NextCommand: nextCommand}
		}
	}
	for _, surface := range report.Surfaces {
		if surface.Intent.Present && surface.Intent.Active {
			nextCommand = fmt.Sprintf("packy status %s --surface %s", p.ID, surface.Surface)
			return ShowDecisionSummary{WhatWillChange: strings.Join(changes, "; "), Risks: risks, NextCommand: nextCommand}
		}
	}
	for _, surface := range report.Surfaces {
		if report.LifecycleAvailability.FreshActivationAvailable && slices.Contains(p.Surfaces, surface.Surface) && surface.Contract.SelectionValidity.All.Available {
			nextCommand = fmt.Sprintf("packy activate %s --surface %s --dry-run", p.ID, surface.Surface)
			break
		}
	}
	return ShowDecisionSummary{WhatWillChange: strings.Join(changes, "; "), Risks: risks, NextCommand: nextCommand}
}

func showResourceTotal(counts pack.ResourceCounts) int {
	return counts.Skills + counts.Instructions +
		counts.Agents + counts.Assets + counts.Notices
}

func joinShowSurfaces(surfaces []pack.Surface) string {
	values := make([]string, len(surfaces))
	for i, surface := range surfaces {
		values[i] = string(surface)
	}
	return strings.Join(values, ", ")
}

// ShowLifecycleAvailability makes withdrawal remediation explicit without
// conflating catalog selection with lifecycle access for existing intents.
type ShowLifecycleAvailability struct {
	FreshActivationAvailable bool
	CatalogUpdateAvailable   bool
	LifecycleVerbsAvailable  bool
	AutomaticDowngrade       bool
}

// Show returns catalog metadata, portable per-surface contracts, and durable
// surface-local intent facts. It performs no host inspection or mutation.
func Show(ctx context.Context, deps Deps, id string) (ShowReport, error) {
	return withCatalogObservation(ctx, newEngine(deps), func(locked engine) (ShowReport, error) {
		return locked.show(ctx, id)
	})
}

func (f engine) show(ctx context.Context, id string) (ShowReport, error) {
	if f.Receipts == nil {
		return ShowReport{}, fmt.Errorf("surface intent observation is not configured")
	}
	detail, current, err := f.showDetailForLifecycle(ctx, id)
	if err != nil {
		return ShowReport{}, err
	}

	p := detail.Pack
	report := ShowReport{
		CatalogState:      "current",
		Catalog:           f.Catalog.Disclosure(p.CatalogRef),
		Detail:            detail,
		CatalogIdentity:   packCatalogIdentity(p),
		ResourceCounts:    p.ResourceCounts(),
		ResourceInventory: detail.ResourceInventory,
		ResourceGraph:     ResourceGraphFor(p, pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, true),
		LifecycleAvailability: ShowLifecycleAvailability{
			FreshActivationAvailable: current,
			CatalogUpdateAvailable:   current,
			LifecycleVerbsAvailable:  true,
			AutomaticDowngrade:       false,
		},
		Surfaces: make([]ShowSurfaceReport, 0, len(p.Surfaces)),
	}
	if !current {
		report.CatalogState = "retained"
	}
	surfaceIntents := make(map[pack.Surface]receipt.ActivationIntent)
	surfacePacks := make(map[pack.Surface]pack.Pack)
	surfaceSet := make(map[pack.Surface]bool, len(p.Surfaces))
	for _, surface := range p.Surfaces {
		surfaceSet[surface] = true
	}
	for _, surface := range statusSurfaces() {
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err != nil {
			return ShowReport{}, fmt.Errorf("load %s surface intent: %w", surface, err)
		}
		intent, present := intentForPack(state, p.ID, surface)
		if !present {
			continue
		}
		surfaceIntents[surface] = intent
		surfaceSet[surface] = true
		if intent.Active {
			retained, err := f.Catalog.ResolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
			if err != nil {
				return ShowReport{}, fmt.Errorf("resolve %s retained surface contract: %w", surface, err)
			}
			surfacePacks[surface] = retained
		}
	}
	surfaces := make([]pack.Surface, 0, len(surfaceSet))
	for surface := range surfaceSet {
		surfaces = append(surfaces, surface)
	}
	sort.Slice(surfaces, func(i, j int) bool { return surfaces[i] < surfaces[j] })
	for _, surface := range surfaces {
		intent, present := surfaceIntents[surface]
		aliases := []receipt.SurfaceAlias{}
		if present {
			aliases = canonicalShowAliases(intent.Aliases)
		}
		contractPack := p
		if retained, ok := surfacePacks[surface]; ok {
			contractPack = retained
		}
		report.Surfaces = append(report.Surfaces, ShowSurfaceReport{
			Surface:         surface,
			CatalogIdentity: packCatalogIdentity(contractPack),
			Contract:        LifecycleContractFor(contractPack, surface, aliases),
			Intent: ShowIntent{
				Present:  present,
				Active:   present && intent.Active,
				Version:  intent.Version,
				Revision: intent.Revision,
				Aliases:  receipt.CloneAliases(aliases),
			},
		})
	}
	return report, nil
}

func packCatalogIdentity(pack pack.Pack) PackCatalogIdentity {
	return PackCatalogIdentity{PackID: pack.ID, Version: pack.Version, SchemaVersion: 1, Limitation: packCatalogAuthority}
}

func (f engine) showDetailForLifecycle(ctx context.Context, id string) (pack.CatalogDetail, bool, error) {
	if _, current := f.Catalog.CatalogMetadataIfPresent(id); current {
		detail, err := f.Catalog.ShowDetail(ctx, id)
		return detail, true, err
	}
	for _, surface := range statusSurfaces() {
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err != nil {
			return pack.CatalogDetail{}, false, fmt.Errorf("load %s surface intent: %w", surface, err)
		}
		intent, installed := intentForPack(state, id, surface)
		if !installed || !intent.Active {
			continue
		}
		p, err := f.Catalog.ResolveIntentPackAt(ctx, id, intent.Version, intent.CatalogRef)
		if err != nil {
			return pack.CatalogDetail{}, false, err
		}
		return pack.CatalogDetailFor(p), false, nil
	}
	return pack.CatalogDetail{}, false, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q in the current catalog; run `packy list` to see available packs", id)}
}

func canonicalShowAliases(aliases []receipt.SurfaceAlias) []receipt.SurfaceAlias {
	result := receipt.CloneAliases(aliases)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Kind != result[j].Kind {
			return result[i].Kind < result[j].Kind
		}
		if result[i].ID != result[j].ID {
			return result[i].ID < result[j].ID
		}
		return result[i].Name < result[j].Name
	})
	return result
}
