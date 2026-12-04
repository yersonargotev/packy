package lifecycle

import (
	"fmt"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/reportredaction"
	"github.com/yersonargotev/packy/internal/receipt"
)

// SensitiveEffectOrigin binds manifest-declared authority and effect facts to
// the exact selected resource and root-to-resource dependency chain that
// introduces them.
type SensitiveEffectOrigin struct {
	Pack               string                   `json:"pack"`
	Resource           pack.ResourceIdentity    `json:"resource"`
	Root               pack.ResourceIdentity    `json:"root"`
	DependencyChain    []pack.ResourceIdentity  `json:"dependency_chain"`
	PromptAuthorities  []string                 `json:"prompt_authorities"`
	RuntimeAuthorities []RuntimeAuthorityOrigin `json:"runtime_authorities"`
	RuntimeEffects     []RuntimeEffectOrigin    `json:"runtime_effects"`
}

type RuntimeAuthorityOrigin struct {
	ModeID string                    `json:"mode_id"`
	Kind   pack.RuntimeAuthorityKind `json:"kind"`
	Scope  pack.RuntimeScope         `json:"scope,omitempty"`
}

type RuntimeEffectOrigin struct {
	ModeID string                 `json:"mode_id"`
	Kind   pack.RuntimeEffectKind `json:"kind"`
	Scope  pack.RuntimeScope      `json:"scope,omitempty"`
}

// LifecycleContract is the canonical, host-neutral description rendered by
// every lifecycle entry point. Renderers must not reconstruct these facts
// from a manifest.
type LifecycleContract struct {
	ResourceDefinitions   []pack.ResourceDefinition  `json:"resource_definitions"`
	Compatibility         Compatibility              `json:"compatibility,omitempty"`
	CompatibilityObserved bool                       `json:"-"`
	Counts                pack.ResourceCounts        `json:"logical_resource_counts"`
	DependencyClosure     []string                   `json:"dependency_closure"`
	Bindings              []receipt.LifecycleBinding `json:"bindings"`
	Exclusions            []LifecycleExclusion       `json:"exclusions"`
	OptionalModes         []pack.OptionalMode        `json:"optional_modes"`
	PromptAuthorities     []string                   `json:"prompt_authorities"`
	Aliases               []receipt.SurfaceAlias     `json:"aliases"`
	AuthorityDisclosure   string                     `json:"authority_disclosure"`
	ResourceGraph         pack.ResourceGraph         `json:"resource_graph"`
	SelectionValidity     pack.SelectionValidity     `json:"selection_validity"`
}

// LifecycleExclusion reports one current Managed Pack surface outcome that
// explains compatibility without being mistaken for a runtime projection.
type LifecycleExclusion struct {
	ID           string       `json:"id"`
	ResourceKind string       `json:"resource_kind,omitempty"`
	Surface      pack.Surface `json:"surface,omitempty"`
	Mode         string       `json:"mode,omitempty"`
	Code         string       `json:"code,omitempty"`
	Reason       string       `json:"reason"`
}

type Compatibility string

const (
	CompatibilityComplete Compatibility = "complete"
	CompatibilityDegraded Compatibility = "degraded"
	CompatibilityBlocked  Compatibility = "blocked"
)

// LifecycleContractFor derives the complete portable contract for one
// surface. Every slice is allocated so JSON preserves [] rather than null.
func LifecycleContractFor(p pack.Pack, surface pack.Surface, aliases []receipt.SurfaceAlias) LifecycleContract {
	p = pack.ResolvePackForSurface(p, surface)
	contract := LifecycleContract{
		ResourceDefinitions: pack.ResourceDefinitionsFor(p, surface),
		Compatibility:       compatibilityFor(p, surface), CompatibilityObserved: true,
		Counts: p.ResourceCounts(), DependencyClosure: []string{}, Bindings: []receipt.LifecycleBinding{},
		Exclusions: []LifecycleExclusion{}, OptionalModes: []pack.OptionalMode{}, PromptAuthorities: []string{}, Aliases: []receipt.SurfaceAlias{},
		AuthorityDisclosure: "Activation grants only the sealed local projection actions; later workflow effects require host approval.",
		ResourceGraph:       ResourceGraphForSurface(p, pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, surface, true),
		SelectionValidity:   pack.SelectionValidityFor(p, surface),
	}
	authorities := []string{}
	for _, resource := range p.Resources {
		resolved := ResourceWithSurfaceAlias(resource, aliases, surface)
		for _, binding := range resolved.Bindings {
			if binding.Surface != surface {
				continue
			}
			contract.Bindings = append(contract.Bindings, receipt.LifecycleBinding{
				ClientProjection: cloneClientProjection(binding.ClientProjection),
				Kind:             resource.Kind, ID: resource.ID, Projection: binding.Projection, Name: binding.Name,
				Invocation: binding.Invocation, Mode: binding.Mode, Degradation: binding.Degradation, Sharing: binding.Sharing,
			})
			authorities = append(authorities, resource.Permissions...)
		}
	}
	sort.Slice(contract.Bindings, func(i, j int) bool {
		a, b := contract.Bindings[i], contract.Bindings[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		if a.Projection != b.Projection {
			return a.Projection < b.Projection
		}
		return a.Name < b.Name
	})
	contract.PromptAuthorities = pack.SortedUnique(authorities)
	for _, resource := range p.Resources {
		for _, exclusion := range resource.SurfaceExclusions {
			if exclusion.Surface == surface {
				contract.Exclusions = append(contract.Exclusions, LifecycleExclusion{ID: resource.Kind + ":" + resource.ID, ResourceKind: resource.Kind, Surface: surface, Mode: exclusion.Mode, Code: exclusion.Code, Reason: exclusion.Reason})
			}
		}
	}
	sort.Slice(contract.Exclusions, func(i, j int) bool {
		if contract.Exclusions[i].ID != contract.Exclusions[j].ID {
			return contract.Exclusions[i].ID < contract.Exclusions[j].ID
		}
		return contract.Exclusions[i].Code < contract.Exclusions[j].Code
	})
	contract.OptionalModes = append(contract.OptionalModes, p.Contract.OptionalModes...)
	for i := range contract.OptionalModes {
		contract.OptionalModes[i].Authorities = pack.SortedUnique(contract.OptionalModes[i].Authorities)
		authorities = append(authorities, contract.OptionalModes[i].Authorities...)
	}
	sort.Slice(contract.OptionalModes, func(i, j int) bool { return contract.OptionalModes[i].ID < contract.OptionalModes[j].ID })
	contract.PromptAuthorities = pack.SortedUnique(authorities)
	contract.Aliases = append(contract.Aliases, aliases...)
	sort.Slice(contract.Aliases, func(i, j int) bool {
		if contract.Aliases[i].Kind != contract.Aliases[j].Kind {
			return contract.Aliases[i].Kind < contract.Aliases[j].Kind
		}
		if contract.Aliases[i].ID != contract.Aliases[j].ID {
			return contract.Aliases[i].ID < contract.Aliases[j].ID
		}
		return contract.Aliases[i].Name < contract.Aliases[j].Name
	})
	return contract
}

// ResourceGraphFor returns deterministic graph facts. When inventory is true,
// resources outside a custom closure are retained as unselected facts.
func ResourceGraphFor(p pack.Pack, selection pack.ResourceSelection, inventory bool) pack.ResourceGraph {
	selection, err := pack.CanonicalSelection(selection)
	if err != nil {
		return pack.ResourceGraph{Resources: []pack.ResourceClosureFact{}}
	}
	roots, err := pack.ResourceSelectionRoots(p, selection)
	if err != nil {
		return pack.ResourceGraph{Resources: []pack.ResourceClosureFact{}}
	}
	ordered, chains, err := pack.ResolveResourceClosure(p, roots)
	if err != nil {
		return pack.ResourceGraph{Resources: []pack.ResourceClosureFact{}}
	}
	source := ordered
	if inventory {
		source = p.Resources
	}
	facts := make([]pack.ResourceClosureFact, 0, len(source))
	for _, resource := range source {
		identity := pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
		chain, selected := chains[identity.String()]
		if !selected && !inventory {
			continue
		}
		role := pack.ResourceRoleDependency
		switch {
		case !selected:
			role = pack.ResourceRoleUnselected
		case resource.Kind == "asset":
			role = pack.ResourceRoleAsset
		case resource.Kind == "notice":
			role = pack.ResourceRoleNotice
		case len(chain) == 1:
			role = pack.ResourceRoleRoot
		}
		facts = append(facts, pack.ResourceClosureFact{
			Resource: identity, Role: role, DependencyChain: append([]pack.ResourceIdentity{}, chain...),
			Requires: pack.ResourceIdentities(resource.Requires), Notices: pack.ResourceIdentities(resource.Notices),
		})
	}
	if inventory {
		sort.Slice(facts, func(i, j int) bool { return facts[i].Resource.String() < facts[j].Resource.String() })
	}
	return pack.ResourceGraph{Resources: facts}
}

// ResourceGraphForSurface includes dependencies contributed by the selected
// surface capabilities in the resource closure.
func ResourceGraphForSurface(p pack.Pack, selection pack.ResourceSelection, surface pack.Surface, inventory bool) pack.ResourceGraph {
	return ResourceGraphFor(pack.WithSurfaceCapabilityDependencies(p, surface), selection, inventory)
}

func SensitiveEffectOriginsFor(p pack.Pack, selection pack.ResourceSelection) []SensitiveEffectOrigin {
	resources := make(map[string]pack.Resource, len(p.Resources))
	for _, resource := range p.Resources {
		resources[(pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}).String()] = resource
	}
	selection, err := pack.CanonicalSelection(selection)
	if err != nil {
		return []SensitiveEffectOrigin{}
	}
	roots, err := pack.ResourceSelectionRoots(p, selection)
	if err != nil {
		return []SensitiveEffectOrigin{}
	}
	origins := []SensitiveEffectOrigin{}
	for _, root := range roots {
		paths, err := resourceDependencyPaths(p, root)
		if err != nil {
			return []SensitiveEffectOrigin{}
		}
		identities := make([]string, 0, len(paths))
		for identity := range paths {
			identities = append(identities, identity)
		}
		sort.Strings(identities)
		for _, identity := range identities {
			resource := resources[identity]
			promptAuthorities, runtimeAuthorities, runtimeEffects := resourceSensitiveFacts(resource)
			if len(promptAuthorities) == 0 && len(runtimeAuthorities) == 0 && len(runtimeEffects) == 0 {
				continue
			}
			resourceIdentity := pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
			for _, path := range paths[identity] {
				origins = append(origins, SensitiveEffectOrigin{
					Pack: p.ID, Resource: resourceIdentity, Root: root,
					DependencyChain:   append([]pack.ResourceIdentity{}, path...),
					PromptAuthorities: promptAuthorities, RuntimeAuthorities: runtimeAuthorities, RuntimeEffects: runtimeEffects,
				})
			}
		}
	}
	sort.Slice(origins, func(i, j int) bool {
		return sensitiveEffectOriginKey(origins[i]) < sensitiveEffectOriginKey(origins[j])
	})
	return origins
}

func sensitiveEffectOriginsForSurface(p pack.Pack, selection pack.ResourceSelection, surface pack.Surface) []SensitiveEffectOrigin {
	return SensitiveEffectOriginsFor(pack.WithSurfaceCapabilityDependencies(p, surface), selection)
}

func resourceDependencyPaths(p pack.Pack, root pack.ResourceIdentity) (map[string][][]pack.ResourceIdentity, error) {
	resources := make(map[string]pack.Resource, len(p.Resources))
	for _, resource := range p.Resources {
		resources[(pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}).String()] = resource
	}
	paths := map[string][][]pack.ResourceIdentity{}
	seenPaths := map[string]bool{}
	var visit func(string, []pack.ResourceIdentity) error
	visit = func(identity string, path []pack.ResourceIdentity) error {
		resource, ok := resources[identity]
		if !ok {
			return fmt.Errorf("custom resource selection root or dependency %q does not exist in pack %q", identity, p.ID)
		}
		for _, member := range path {
			if member.String() == identity {
				return nil
			}
		}
		candidate := append(append([]pack.ResourceIdentity{}, path...), pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID})
		key := identity + "\x00" + identityChainKey(candidate)
		if !seenPaths[key] {
			paths[identity] = append(paths[identity], candidate)
			seenPaths[key] = true
		}
		dependencies := append([]string(nil), resource.Requires...)
		sort.Strings(dependencies)
		for _, dependency := range dependencies {
			if err := visit(dependency, candidate); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(root.String(), nil); err != nil {
		return nil, err
	}
	dependencyPaths := make(map[string][][]pack.ResourceIdentity, len(paths))
	for identity, values := range paths {
		dependencyPaths[identity] = append([][]pack.ResourceIdentity(nil), values...)
	}
	for identity, values := range dependencyPaths {
		notices := append([]string(nil), resources[identity].Notices...)
		sort.Strings(notices)
		for _, notice := range notices {
			resource, ok := resources[notice]
			if !ok {
				return nil, fmt.Errorf("resource %q notice %q does not exist in pack %q", identity, notice, p.ID)
			}
			for _, path := range values {
				candidate := append(append([]pack.ResourceIdentity{}, path...), pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID})
				key := notice + "\x00" + identityChainKey(candidate)
				if !seenPaths[key] {
					paths[notice] = append(paths[notice], candidate)
					seenPaths[key] = true
				}
			}
		}
	}
	for identity := range paths {
		sort.Slice(paths[identity], func(i, j int) bool {
			return pack.IdentityChainLess(paths[identity][i], paths[identity][j])
		})
	}
	return paths, nil
}

func identityChainKey(values []pack.ResourceIdentity) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, value.String())
	}
	return strings.Join(parts, "\x00")
}

func resourceSensitiveFacts(resource pack.Resource) ([]string, []RuntimeAuthorityOrigin, []RuntimeEffectOrigin) {
	promptAuthorities := pack.SortedUnique(resource.Permissions)
	runtimeAuthorities := []RuntimeAuthorityOrigin{}
	runtimeEffects := []RuntimeEffectOrigin{}
	for _, mode := range resource.RuntimeModes {
		for _, authority := range mode.Authorities {
			runtimeAuthorities = append(runtimeAuthorities, RuntimeAuthorityOrigin{ModeID: mode.ID, Kind: authority.Kind, Scope: authority.Scope})
		}
		for _, effect := range mode.Effects {
			runtimeEffects = append(runtimeEffects, RuntimeEffectOrigin{ModeID: mode.ID, Kind: effect.Kind, Scope: effect.Scope})
		}
	}
	sort.Slice(runtimeAuthorities, func(i, j int) bool {
		return runtimeOriginKey(runtimeAuthorities[i].ModeID, string(runtimeAuthorities[i].Kind), string(runtimeAuthorities[i].Scope)) <
			runtimeOriginKey(runtimeAuthorities[j].ModeID, string(runtimeAuthorities[j].Kind), string(runtimeAuthorities[j].Scope))
	})
	sort.Slice(runtimeEffects, func(i, j int) bool {
		return runtimeOriginKey(runtimeEffects[i].ModeID, string(runtimeEffects[i].Kind), string(runtimeEffects[i].Scope)) <
			runtimeOriginKey(runtimeEffects[j].ModeID, string(runtimeEffects[j].Kind), string(runtimeEffects[j].Scope))
	})
	return promptAuthorities, runtimeAuthorities, runtimeEffects
}

func runtimeOriginKey(modeID, kind, scope string) string {
	return modeID + "\x00" + kind + "\x00" + scope
}

func sensitiveEffectOriginKey(origin SensitiveEffectOrigin) string {
	chain := make([]string, 0, len(origin.DependencyChain))
	for _, identity := range origin.DependencyChain {
		chain = append(chain, identity.String())
	}
	return origin.Pack + "\x00" + origin.Root.String() + "\x00" + origin.Resource.String() + "\x00" + strings.Join(chain, "\x00")
}

func cloneSensitiveEffectOrigins(values []SensitiveEffectOrigin) []SensitiveEffectOrigin {
	result := make([]SensitiveEffectOrigin, len(values))
	copy(result, values)
	for i := range result {
		result[i].DependencyChain = append([]pack.ResourceIdentity(nil), result[i].DependencyChain...)
		result[i].PromptAuthorities = append([]string(nil), result[i].PromptAuthorities...)
		result[i].RuntimeAuthorities = append([]RuntimeAuthorityOrigin(nil), result[i].RuntimeAuthorities...)
		result[i].RuntimeEffects = append([]RuntimeEffectOrigin(nil), result[i].RuntimeEffects...)
	}
	return result
}

func sensitiveEffectOriginsForComposition(packs []pack.Pack, activations []PlannedActivation, intents []receipt.ActivationIntent, requestedPackID string, requestedSelection pack.ResourceSelection, surface pack.Surface) []SensitiveEffectOrigin {
	selections := make(map[string]pack.ResourceSelection, len(packs))
	for _, intent := range intents {
		selections[intent.PackID] = pack.CloneSelection(intent.Selection)
	}
	for _, activation := range activations {
		selections[activation.Pack.ID] = pack.CloneSelection(activation.Selection)
	}
	if requestedPackID != "" {
		selections[requestedPackID] = pack.CloneSelection(requestedSelection)
	}
	origins := []SensitiveEffectOrigin{}
	for _, p := range packs {
		selection, ok := selections[p.ID]
		if !ok {
			selection = pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}
		}
		origins = append(origins, sensitiveEffectOriginsForSurface(p, selection, surface)...)
	}
	sort.Slice(origins, func(i, j int) bool {
		return sensitiveEffectOriginKey(origins[i]) < sensitiveEffectOriginKey(origins[j])
	})
	return origins
}

func compatibilityFor(p pack.Pack, surface pack.Surface) Compatibility {
	result := CompatibilityComplete
	resources := make(map[string]pack.Resource, len(p.Resources))
	included := make(map[string]bool, len(p.Resources))
	for _, resource := range p.Resources {
		resources[resource.Kind+":"+resource.ID] = resource
		if resource.Kind == "asset" || resource.Kind == "notice" {
			continue
		}
		outcome := false
		for _, binding := range resource.Bindings {
			if binding.Surface != surface {
				continue
			}
			outcome = true
			included[resource.Kind+":"+resource.ID] = true
			if binding.Mode != "native" || binding.Degradation != "" {
				result = CompatibilityDegraded
			}
		}
		for _, exclusion := range resource.SurfaceExclusions {
			if exclusion.Surface != surface {
				continue
			}
			outcome = true
			if exclusion.Mode == "mandatory" {
				return CompatibilityBlocked
			}
			result = CompatibilityDegraded
		}
		if !outcome {
			return CompatibilityBlocked
		}
	}
	// Assets have no standalone surface outcome. They participate only when a
	// compatible runtime consumer reaches them through its declared closure.
	visiting := map[string]bool{}
	var closureCompatible func(string) bool
	closureCompatible = func(identity string) bool {
		if visiting[identity] {
			return true
		}
		resource, ok := resources[identity]
		if !ok || resource.Kind == "notice" {
			return false
		}
		if resource.Kind != "asset" && !included[identity] {
			return false
		}
		visiting[identity] = true
		defer delete(visiting, identity)
		for _, dependency := range resource.Requires {
			if !closureCompatible(dependency) {
				return false
			}
		}
		return true
	}
	for identity := range included {
		if !closureCompatible(identity) {
			return CompatibilityBlocked
		}
	}
	return result
}

func (p ReconciliationPlan) LifecycleContract() LifecycleContract {
	contract := LifecycleContractFor(p.pack, p.surface, p.aliases)
	contract.ResourceGraph = ResourceGraphForSurface(p.pack, p.selection, p.surface, false)
	contract.ResourceDefinitions = pack.DefinitionsInGraph(contract.ResourceDefinitions, contract.ResourceGraph)
	if p.selectionValidity.Roots != nil {
		contract.SelectionValidity = p.selectionValidity
	}
	if contract.CompatibilityObserved && len(p.blockers) > 0 {
		contract.Compatibility = CompatibilityBlocked
	}
	return contract
}

// DocumentRevision is the revision of the installed Pack receipt document
// this plan was previewed from.
func (p ReconciliationPlan) DocumentRevision() int { return p.documentRevision }

// CanonicalSelection is the plan's resource selection in canonical form: an
// all selection has no roots and custom roots are distinct and ordered.
func (p ReconciliationPlan) CanonicalSelection() pack.ResourceSelection {
	selection, _ := pack.CanonicalSelection(p.selection)
	return selection
}

// ContractDiff classifies the Pack resources this plan adds, changes,
// removes, and retains against the contract the surface had before it.
type ContractDiff struct {
	BaselineAvailable bool
	UnavailableReason string
	Added             []string
	Changed           []string
	Removed           []string
	Retained          []string
}

// ContractDiff compares the plan's contract with the surface's prior one. An
// update whose prior contract is unknown reports no baseline.
func (p ReconciliationPlan) ContractDiff() ContractDiff {
	before := p.beforeCompositionFacts
	if p.operation != OperationDeactivate {
		before = p.contractBaselineFacts
	}
	baselineAvailable := p.operation != OperationUpdate || p.contractBaselineFacts != nil
	return lifecycleContractDiff(before, p.compositionFacts, baselineAvailable)
}

// RedactedAction is action as a lifecycle report discloses it. Host effects
// can carry complete merged documents so an adapter can apply the sealed plan;
// a report discloses the ordered effect without raw owned or mixed-store
// content, environment values, or host paths.
func RedactedAction(action ProjectionAction) ProjectionAction {
	originalSource, originalTarget, originalCommand := action.Source, action.Target, action.Command
	action.Content = ""
	action.Args = reportredaction.EnvironmentArguments(action.Args)
	action.Source = portableProjectionTarget(action.Source)
	action.Target = portableProjectionTarget(action.Target)
	action.Command = portableProjectionTarget(action.Command)
	replacements := []struct{ original, portable string }{
		{originalSource, action.Source},
		{originalTarget, action.Target},
		{originalCommand, action.Command},
	}
	sort.SliceStable(replacements, func(i, j int) bool {
		if len(replacements[i].original) != len(replacements[j].original) {
			return len(replacements[i].original) > len(replacements[j].original)
		}
		return replacements[i].original < replacements[j].original
	})
	for _, replacement := range replacements {
		if replacement.original != "" && replacement.original != replacement.portable {
			action.Description = strings.ReplaceAll(action.Description, replacement.original, replacement.portable)
		}
	}
	return action
}

func lifecycleContractDiff(before, after []pack.Pack, baselineAvailable bool) ContractDiff {
	diff := ContractDiff{BaselineAvailable: baselineAvailable, Added: []string{}, Changed: []string{}, Removed: []string{}, Retained: []string{}}
	if !baselineAvailable {
		diff.UnavailableReason = "historical_contract_unavailable"
		return diff
	}
	prior, next := map[string]string{}, map[string]string{}
	collect := func(target map[string]string, packs []pack.Pack) {
		for _, pack := range packs {
			for _, resource := range pack.Resources {
				target[resource.Kind+":"+resource.ID] = digestJSON(resource)
			}
		}
	}
	collect(prior, before)
	collect(next, after)
	for id, digest := range next {
		if old, ok := prior[id]; !ok {
			diff.Added = append(diff.Added, id)
		} else if old != digest {
			diff.Changed = append(diff.Changed, id)
		} else {
			diff.Retained = append(diff.Retained, id)
		}
	}
	for id := range prior {
		if _, ok := next[id]; !ok {
			diff.Removed = append(diff.Removed, id)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Changed)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Retained)
	return diff
}

// ReportSafeError removes sealed action payloads and environment values from
// lifecycle diagnostics without changing their errors.Is/As identity.
func ReportSafeError(err error, plan *ReconciliationPlan) error {
	if plan == nil {
		return err
	}
	argumentSets := make([][]string, 0)
	sealedPayloads := make([]string, 0)
	for _, phase := range plan.phases {
		for _, action := range phase.Actions {
			argumentSets = append(argumentSets, action.Args)
			sealedPayloads = append(sealedPayloads, action.Content)
		}
	}
	return reportredaction.Error(err, argumentSets, sealedPayloads)
}

func reportSafeObservationText(value string, projections []ObservedProjection) string {
	argumentSets := make([][]string, 0, len(projections))
	sealedPayloads := make([]string, 0, len(projections))
	for _, projection := range projections {
		argumentSets = append(argumentSets, projection.Action.Args)
		sealedPayloads = append(sealedPayloads, projection.Action.Content)
	}
	return reportredaction.Text(value, argumentSets, sealedPayloads)
}
