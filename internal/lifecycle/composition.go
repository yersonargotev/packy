package lifecycle

import (
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

type ActivationRole string

const (
	ActivationRequested        ActivationRole = "requested"
	ActivationExplicit         ActivationRole = "explicit"
	ActivationRequired         ActivationRole = "required"
	ActivationExplicitRequired ActivationRole = "explicit-required"
	ActivationInactive         ActivationRole = "inactive"
)

type PlannedActivation struct {
	Pack      pack.Pack
	Role      ActivationRole
	Selection pack.ResourceSelection
}

type composition struct {
	requested   pack.Pack
	surface     pack.Surface
	packs       []pack.Pack
	activations []PlannedActivation
	blockers    []pack.PlanBlocker
	intentFacts []receipt.ActivationIntent
}

func (c composition) combinedPack() pack.Pack {
	if len(c.packs) == 0 {
		return pack.Pack{ID: c.requested.ID, Version: c.requested.Version, Surfaces: []pack.Surface{c.surface}, ReadinessObligations: append([]pack.ReadinessObligation(nil), c.requested.ReadinessObligations...), Resources: []pack.Resource{}, Requires: pack.Requirements{Tools: []string{}}}
	}
	return pack.ClonePack(c.packs[0])
}

func (f engine) compose(requested pack.Pack, state receipt.ActivationState, surface pack.Surface, useRequestedIntent bool) (composition, error) {
	return f.composeProject(requested, state, surface, nil)
}

func (f engine) composeProject(requested pack.Pack, state receipt.ActivationState, surface pack.Surface, projectAliases []receipt.SurfaceAlias) (composition, error) {
	selection := pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}
	aliases := receipt.CloneAliases(projectAliases)
	var intentFacts []receipt.ActivationIntent
	if intent, ok := intentForPack(state, requested.ID, surface); ok {
		selection = pack.CloneSelection(intent.Selection)
		if projectAliases == nil {
			aliases = receipt.CloneAliases(intent.Aliases)
		}
		intentFacts = []receipt.ActivationIntent{intent}
	}
	selected, err := pack.SelectPackResourcesForSurface(requested, selection, surface)
	if err != nil {
		return composition{}, err
	}
	for i := range selected.Resources {
		selected.Resources[i] = ResourceWithSurfaceAlias(selected.Resources[i], aliases, surface)
	}
	result := composition{
		requested:   requested,
		surface:     surface,
		packs:       []pack.Pack{selected},
		activations: []PlannedActivation{{Pack: selected, Role: ActivationRequested, Selection: selection}},
		intentFacts: intentFacts,
	}
	return result, nil
}

func (f engine) composeWithout(requested pack.Pack, state receipt.ActivationState, surface pack.Surface) composition {
	return composition{requested: requested, surface: surface, packs: []pack.Pack{}, activations: []PlannedActivation{}, intentFacts: []receipt.ActivationIntent{}}
}

func (c composition) identityDigest() string {
	return digestJSON(struct {
		Packs       []pack.Pack
		Activations []PlannedActivation
		Blockers    []pack.PlanBlocker
		Intents     []receipt.ActivationIntent
	}{c.packs, c.activations, c.blockers, c.intentFacts})
}

// ResourceWithSurfaceAlias applies the explicit aliases naming this resource
// to its binding on surface. An aliased skill renders its SKILL.md name too.
func ResourceWithSurfaceAlias(resource pack.Resource, aliases []receipt.SurfaceAlias, surface pack.Surface) pack.Resource {
	resource.Bindings = append([]pack.Binding(nil), resource.Bindings...)
	for i := range resource.Bindings {
		binding := &resource.Bindings[i]
		if binding.Surface != surface {
			continue
		}
		for _, alias := range aliases {
			if alias.Kind == resource.Kind && alias.ID == resource.ID {
				binding.Aliased = true
				if resource.RendersSkillTree(surface) {
					binding.Invocation = pack.RenamedSkillInvocation(*binding, alias.Name)
				}
				binding.Name = alias.Name
			}
		}
	}
	return resource
}

func intentIsExplicit(receipt.ActivationIntent) bool { return true }

func packHasAliasTarget(pack pack.Pack, alias receipt.SurfaceAlias, surface pack.Surface) bool {
	for _, resource := range pack.Resources {
		if resource.Kind != alias.Kind || resource.ID != alias.ID {
			continue
		}
		for _, binding := range resource.Bindings {
			if binding.Surface == surface {
				return true
			}
		}
	}
	return false
}
