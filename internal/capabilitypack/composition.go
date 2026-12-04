package capabilitypack

type ActivationRole string

const (
	ActivationRequested        ActivationRole = "requested"
	ActivationExplicit         ActivationRole = "explicit"
	ActivationRequired         ActivationRole = "required"
	ActivationExplicitRequired ActivationRole = "explicit-required"
	ActivationInactive         ActivationRole = "inactive"
)

type PlannedActivation struct {
	Pack      Pack
	Role      ActivationRole
	Selection ResourceSelection
}

type composition struct {
	requested   Pack
	surface     Surface
	packs       []Pack
	activations []PlannedActivation
	blockers    []PlanBlocker
	intentFacts []ActivationIntent
}

func (c composition) combinedPack() Pack {
	if len(c.packs) == 0 {
		return Pack{ID: c.requested.ID, Version: c.requested.Version, Surfaces: []Surface{c.surface}, ReadinessObligations: append([]ReadinessObligation(nil), c.requested.ReadinessObligations...), Resources: []Resource{}, Requires: Requirements{Tools: []string{}}}
	}
	return ClonePack(c.packs[0])
}

func (f engine) compose(requested Pack, state ActivationState, surface Surface, useRequestedIntent bool) (composition, error) {
	return f.composeProject(requested, state, surface, nil)
}

func (f engine) composeProject(requested Pack, state ActivationState, surface Surface, projectAliases []SurfaceAlias) (composition, error) {
	selection := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	aliases := CloneAliases(projectAliases)
	var intentFacts []ActivationIntent
	if intent, ok := intentForPack(state, requested.ID, surface); ok {
		selection = CloneSelection(intent.Selection)
		if projectAliases == nil {
			aliases = CloneAliases(intent.Aliases)
		}
		intentFacts = []ActivationIntent{intent}
	}
	selected, err := SelectPackResourcesForSurface(requested, selection, surface)
	if err != nil {
		return composition{}, err
	}
	for i := range selected.Resources {
		selected.Resources[i] = ResourceWithSurfaceAlias(selected.Resources[i], aliases, surface)
	}
	result := composition{
		requested:   requested,
		surface:     surface,
		packs:       []Pack{selected},
		activations: []PlannedActivation{{Pack: selected, Role: ActivationRequested, Selection: selection}},
		intentFacts: intentFacts,
	}
	return result, nil
}

func (f engine) composeWithout(requested Pack, state ActivationState, surface Surface) composition {
	return composition{requested: requested, surface: surface, packs: []Pack{}, activations: []PlannedActivation{}, intentFacts: []ActivationIntent{}}
}

func (c composition) identityDigest() string {
	return digestJSON(struct {
		Packs       []Pack
		Activations []PlannedActivation
		Blockers    []PlanBlocker
		Intents     []ActivationIntent
	}{c.packs, c.activations, c.blockers, c.intentFacts})
}

// ResourceWithSurfaceAlias applies the explicit aliases naming this resource
// to its binding on surface. An aliased skill renders its SKILL.md name too.
func ResourceWithSurfaceAlias(resource Resource, aliases []SurfaceAlias, surface Surface) Resource {
	resource.Bindings = append([]Binding(nil), resource.Bindings...)
	for i := range resource.Bindings {
		binding := &resource.Bindings[i]
		if binding.Surface != surface {
			continue
		}
		for _, alias := range aliases {
			if alias.Kind == resource.Kind && alias.ID == resource.ID {
				binding.Aliased = true
				if resource.RendersSkillTree(surface) {
					binding.Invocation = RenamedSkillInvocation(*binding, alias.Name)
				}
				binding.Name = alias.Name
			}
		}
	}
	return resource
}

func intentIsExplicit(ActivationIntent) bool { return true }

func packHasAliasTarget(pack Pack, alias SurfaceAlias, surface Surface) bool {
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
