package claude

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/localprojection"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

// CapabilityPackOwnershipProvider translates lifecycle-owned activation facts
// into Claude host identities. The CLI only wires its immutable catalog view.
type CapabilityPackOwnershipProvider struct {
	store       lifecycle.ActivationStore
	resolve     pack.IntentPackResolver
	layout      CanonicalLayout
	catalogRoot string
}

func NewCapabilityPackOwnershipProvider(store lifecycle.ActivationStore, resolve pack.IntentPackResolver, layout CanonicalLayout, catalogRoot string) CapabilityPackOwnershipProvider {
	return CapabilityPackOwnershipProvider{store: store, resolve: resolve, layout: layout, catalogRoot: catalogRoot}
}

func (o CapabilityPackOwnershipProvider) ObserveOwnership(ctx context.Context) (OwnershipSnapshot, error) {
	state, err := o.store.LoadSnapshot(ctx, pack.SurfaceClaude)
	if err != nil {
		return OwnershipSnapshot{}, err
	}
	intents := activeClaudeIntents(state)
	if len(intents) == 0 {
		return NewOwnershipSnapshot(), nil
	}
	owners := make(map[string]receipt.ProjectionOwnership, len(state.Ownership))
	for _, owner := range state.Ownership {
		logicalID := owner.ProjectionID
		if logicalID == "" {
			logicalID = owner.ID
		}
		if owner.Surface != pack.SurfaceClaude {
			continue
		}
		// Claude's adapter consumes surface-local logical projection IDs. The
		// lifecycle store owns physical targets globally and seals destructive
		// authority independently for each surface.
		owner.ID = logicalID
		owners[logicalID] = owner
	}
	records := []OwnershipRecord{}
	recorded := map[string]bool{}
	for _, intent := range intents {
		p, err := o.resolve(ctx, intent.PackID, intent.Version, intent.CatalogRef)
		if err != nil {
			return OwnershipSnapshot{}, fmt.Errorf("Claude ownership intent %s@%s has no exact registered adapter contract: %w", intent.PackID, intent.Version, err)
		}
		if p.Version != intent.Version {
			return OwnershipSnapshot{}, fmt.Errorf("Claude ownership intent %s@%s has no exact registered adapter contract", intent.PackID, intent.Version)
		}
		p = pack.ResolvePackForSurface(p, pack.SurfaceClaude)
		for _, portableResource := range p.Resources {
			resource := lifecycle.ResourceWithSurfaceAlias(portableResource, intent.Aliases, pack.SurfaceClaude)
			if resource.Kind != "skill" && resource.Kind != "instruction" && resource.Kind != "agent" {
				continue
			}
			name := resource.ID
			var binding *pack.Binding
			for _, candidate := range resource.Bindings {
				if candidate.Surface == pack.SurfaceClaude {
					name = candidate.Name
					copy := candidate
					binding = &copy
					break
				}
			}
			if binding == nil {
				continue
			}
			id := claudeProjectionID(intent.PackID, resource, *binding)
			if recorded[id] {
				continue
			}
			owner, retained := owners[id]
			if !retained {
				continue
			}
			contributors := []string{owner.PackID}
			record := OwnershipRecord{StateOwner: "capabilitypack", ContributorID: owner.PackID, ID: id, Fingerprint: owner.Fingerprint, Contributors: contributors, DeletionAuthorized: true}
			if resource.RendersSkillTree(pack.SurfaceClaude) {
				record.Kind, record.Target = string(lifecycle.ActionSkillTree), filepath.Join(o.layout.SkillsDir, name)
			} else if isClaudeCompositeProjection(p, resource, *binding) {
				composite, err := claudeCompositeSkill(p, resource, *binding, o.catalogRoot)
				if err != nil {
					return OwnershipSnapshot{}, err
				}
				expectedProvenance, err := canonicalCompositeOwnership(composite.Ownership)
				if err != nil {
					return OwnershipSnapshot{}, err
				}
				_ = expectedProvenance
				record.Kind, record.Target = string(ActionSkillTree), filepath.Join(o.layout.SkillsDir, name)
				record.Fingerprint = composite.TreeFingerprint
				record.Composite = composite.Ownership
			} else if resource.Kind == "instruction" {
				record.Kind, record.Target = string(ActionInstructionContribution), o.layout.InstructionsFile
				observation := ObserveInstructions(record.Target)
				record.ContributorID = instructionContributorID(intent.PackID, resource.ID)
				record.Contributors = []string{record.ContributorID}
				record.Fingerprint = observation.Contributions[record.ContributorID]
			} else if resource.Kind == "agent" {
				record.Kind, record.Target = string(ActionAgentFile), filepath.Join(o.layout.AgentsDir, name+".md")
				observed, _, err := localprojection.FingerprintPath(record.Target)
				if err != nil {
					return OwnershipSnapshot{}, err
				}
				record.Fingerprint = observed
			} else {
				record.Kind, record.Target = string(ActionSkillLink), filepath.Join(o.layout.SkillsDir, name)
				source := filepath.Join(resource.CatalogRootOr(o.catalogRoot), filepath.FromSlash(resource.Source))
				expectedSource, err := filepath.EvalSymlinks(source)
				if err != nil {
					return OwnershipSnapshot{}, fmt.Errorf("resolve Claude skill source %s: %w", resource.ID, err)
				}
				expectedSource = filepath.Clean(expectedSource)
				observed := ObserveSkill(record.Target, expectedSource)
				record.Fingerprint = observed.TreeFingerprint
				record.Skill = SkillIdentity{Surface: "claude", ProjectionID: id, Path: record.Target, SymlinkType: "directory", ResolvedTarget: observed.ResolvedTarget, ExpectedSource: expectedSource, SourceTreeFingerprint: observed.TreeFingerprint}
			}
			records = append(records, record)
			recorded[id] = true
		}
	}
	return NewOwnershipSnapshot(records...), nil
}

func activeClaudeIntents(state receipt.ActivationState) []receipt.ActivationIntent {
	if len(state.Intents) == 0 {
		if state.Intent.Active {
			return []receipt.ActivationIntent{state.Intent}
		}
		return nil
	}
	result := []receipt.ActivationIntent{}
	for _, intent := range state.Intents {
		if intent.Active && intent.Surface == pack.SurfaceClaude {
			result = append(result, intent)
		}
	}
	return result
}

func dependencyAssets(p pack.Pack, consumer pack.Resource) []pack.Resource {
	resources := map[string]pack.Resource{}
	for _, resource := range p.Resources {
		resources[resource.Kind+":"+resource.ID] = resource
	}
	seen := map[string]bool{}
	result := []pack.Resource{}
	var visit func(string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		resource, ok := resources[id]
		if !ok {
			return
		}
		if resource.Kind == "asset" {
			result = append(result, resource)
		}
		for _, child := range resource.Requires {
			visit(child)
		}
	}
	for _, id := range consumer.Requires {
		visit(id)
	}
	return result
}
