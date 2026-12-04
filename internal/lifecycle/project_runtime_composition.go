package lifecycle

import (
	"context"
	"fmt"
	"sort"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

type projectRuntimeComposition struct {
	effects        []ProjectRuntimeEffectStatus
	conflict       bool
	conflictDetail string
}

func (f engine) composeProjectRuntime(ctx context.Context, installation ProjectInstallation, surface pack.Surface) (projectRuntimeComposition, error) {
	p := installation.Manifest.Packs[0]
	categories := projectActivationCategories(installation.Lock, surface)
	result := projectRuntimeComposition{effects: pendingProjectRuntimeEffects(categories)}
	if len(result.effects) == 0 || f.Receipts == nil {
		return result, nil
	}
	state, err := loadActivationState(ctx, f.Receipts, surface)
	if err != nil {
		return result, fmt.Errorf("load global activation for project runtime composition: %w", err)
	}
	intent, active := intentForPack(state, p.ID, surface)
	if !active || !intent.Active {
		return result, nil
	}
	globalPack, err := f.Catalog.ResolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
	if err != nil {
		return result, fmt.Errorf("resolve global activation contract %s@%s: %w", intent.PackID, intent.Version, err)
	}
	globalSelected, err := pack.SelectPackResourcesForSurface(globalPack, intent.Selection, surface)
	if err != nil {
		return result, fmt.Errorf("resolve global activation resource selection: %w", err)
	}
	selected := make(map[pack.ResourceIdentity]bool, len(globalSelected.Resources))
	for _, resource := range globalSelected.Resources {
		selected[pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}] = true
	}
	projectBindings := projectRuntimeBindings(installation.Lock.Bindings, surface)
	globalContract := LifecycleContractFor(globalSelected, surface, intent.Aliases)
	globalBindings := globalContract.Bindings
	for i := range globalBindings {
		globalBindings[i].Surface = surface
	}
	globalBindingMap := projectRuntimeBindings(globalBindings, surface)
	globalDetails := projectRuntimeDisclosureSet(globalSelected, surface, globalBindings)
	conflicts := make([]string, 0)
	for i := range result.effects {
		effect := &result.effects[i]
		if !selected[effect.Resource] {
			continue
		}
		effect.GlobalVersion = intent.Version
		if intent.Version != p.Version {
			effect.Coverage = ProjectRuntimeCoverageConflict
			effect.Conflict = fmt.Sprintf("global %s@%s and project %s@%s select %s with different exact contracts", intent.PackID, intent.Version, p.ID, p.Version, effect.Resource)
			conflicts = append(conflicts, effect.Conflict)
			continue
		}
		if digestJSON(projectBindings[effect.Resource]) != digestJSON(globalBindingMap[effect.Resource]) {
			effect.Coverage = ProjectRuntimeCoverageConflict
			effect.Conflict = fmt.Sprintf("global and project bindings or aliases differ for %s", effect.Resource)
			conflicts = append(conflicts, effect.Conflict)
			continue
		}
		key := projectRuntimeDisclosureKey(effect.Category, effect.Resource, effect.Detail)
		if !globalDetails[key] {
			effect.Coverage = ProjectRuntimeCoverageConflict
			effect.Conflict = fmt.Sprintf("global and project sensitive definitions differ for %s", effect.Resource)
			conflicts = append(conflicts, effect.Conflict)
			continue
		}
		effect.Coverage = ProjectRuntimeCoverageInheritedGlobal
	}
	for _, effect := range result.effects {
		result.conflict = result.conflict || effect.Coverage == ProjectRuntimeCoverageConflict
	}
	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		result.conflictDetail = stringsJoinUnique(conflicts, "; ")
	}
	return result, nil
}

func projectRuntimeBindings(bindings []receipt.LifecycleBinding, surface pack.Surface) map[pack.ResourceIdentity][]receipt.LifecycleBinding {
	result := map[pack.ResourceIdentity][]receipt.LifecycleBinding{}
	for _, binding := range bindings {
		if binding.Surface != "" && binding.Surface != surface {
			continue
		}
		binding.Surface = surface
		identity := pack.ResourceIdentity{Kind: binding.Kind, ID: binding.ID}
		result[identity] = append(result[identity], binding)
	}
	for identity := range result {
		sort.Slice(result[identity], func(i, j int) bool { return digestJSON(result[identity][i]) < digestJSON(result[identity][j]) })
	}
	return result
}

func projectRuntimeDisclosureSet(pack pack.Pack, surface pack.Surface, bindings []receipt.LifecycleBinding) map[string]bool {
	lock := ProjectLockProposal{Bindings: bindings, Sensitive: projectSensitiveDisclosures(pack, surface)}
	result := map[string]bool{}
	for _, category := range projectActivationCategories(lock, surface) {
		for _, detail := range category.Details {
			result[projectRuntimeDisclosureKey(category.Kind, detail.Resource, detail.Detail)] = true
		}
	}
	return result
}

func projectRuntimeDisclosureKey(category receipt.ProjectActivationCategory, resource pack.ResourceIdentity, detail string) string {
	return string(category) + "\x00" + resource.String() + "\x00" + detail
}

func stringsJoinUnique(values []string, separator string) string {
	result := ""
	for i, value := range values {
		if i > 0 && value == values[i-1] {
			continue
		}
		if result != "" {
			result += separator
		}
		result += value
	}
	return result
}
