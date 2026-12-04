package lifecycle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

// collisionRemediation is the one command that resolves every collision
// blocker of a preview while preserving the colliding user or Pack content.
type collisionRemediation struct {
	Command string
	Summary string
}

// newCollisionRemediation names each colliding resource, keyed to its
// absolute projection target. It prefers a free <pack>-<id> alias for every
// colliding resource; otherwise it selects every root except the colliding
// ones. It returns false when neither form resolves the collisions.
func newCollisionRemediation(verb string, p pack.Pack, surface pack.Surface, selection pack.ResourceSelection, aliases []receipt.SurfaceAlias, colliding map[pack.ResourceIdentity]string) (collisionRemediation, bool) {
	if len(colliding) == 0 {
		return collisionRemediation{}, false
	}
	resources := make([]pack.ResourceIdentity, 0, len(colliding))
	for resource := range colliding {
		resources = append(resources, resource)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].String() < resources[j].String() })
	command := fmt.Sprintf("packy %s %s --surface %s", verb, p.ID, surface)
	if added, ok := freeCollisionAliases(p, surface, resources, colliding); ok {
		byIdentity := map[string]receipt.SurfaceAlias{}
		for _, alias := range aliases {
			byIdentity[alias.Kind+":"+alias.ID] = alias
		}
		renamed := make([]string, 0, len(added))
		for _, alias := range added {
			byIdentity[alias.Kind+":"+alias.ID] = alias
			renamed = append(renamed, fmt.Sprintf("%s:%s as %s", alias.Kind, alias.ID, alias.Name))
		}
		merged := make([]receipt.SurfaceAlias, 0, len(byIdentity))
		for _, alias := range byIdentity {
			merged = append(merged, alias)
		}
		if err := receipt.CanonicalizeAliases(&merged); err != nil {
			return collisionRemediation{}, false
		}
		command += selectionFlags(selection.Roots, selection.Mode == pack.SelectionCustom)
		for _, alias := range merged {
			command += fmt.Sprintf(" --alias %s:%s=%s", alias.Kind, alias.ID, alias.Name)
		}
		return collisionRemediation{Command: command, Summary: "install " + strings.Join(renamed, ", ")}, true
	}
	roots := []pack.ResourceIdentity{}
	excluded := map[pack.ResourceIdentity]bool{}
	for _, fact := range ResourceGraphForSurface(p, selection, surface, false).Resources {
		if fact.Role != pack.ResourceRoleRoot {
			continue
		}
		if _, ok := colliding[fact.Resource]; ok {
			excluded[fact.Resource] = true
			continue
		}
		roots = append(roots, fact.Resource)
	}
	if len(excluded) != len(colliding) || len(roots) == 0 {
		return collisionRemediation{}, false
	}
	command += selectionFlags(roots, true)
	for _, alias := range aliases {
		command += fmt.Sprintf(" --alias %s:%s=%s", alias.Kind, alias.ID, alias.Name)
	}
	skipped := make([]string, 0, len(resources))
	for _, resource := range resources {
		skipped = append(skipped, resource.String())
	}
	return collisionRemediation{Command: command, Summary: "skip " + strings.Join(skipped, ", ")}, true
}

// freeCollisionAliases returns a <pack>-<id> alias for every colliding skill
// or agent whose renamed sibling target does not exist.
func freeCollisionAliases(p pack.Pack, surface pack.Surface, resources []pack.ResourceIdentity, colliding map[pack.ResourceIdentity]string) ([]receipt.SurfaceAlias, bool) {
	taken := map[string]bool{}
	for _, resource := range p.Resources {
		for _, binding := range resource.Bindings {
			if binding.Surface == surface {
				taken[resource.Kind+":"+binding.Name] = true
			}
		}
	}
	aliases := make([]receipt.SurfaceAlias, 0, len(resources))
	for _, resource := range resources {
		name := p.ID + "-" + resource.ID
		if (resource.Kind != "skill" && resource.Kind != "agent") || len(name) > 64 || !pack.IdPattern.MatchString(name) || taken[resource.Kind+":"+name] {
			return nil, false
		}
		target := colliding[resource]
		extension := ""
		if resource.Kind == "agent" {
			extension = filepath.Ext(target)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(target), name+extension)); !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
		taken[resource.Kind+":"+name] = true
		aliases = append(aliases, receipt.SurfaceAlias{Kind: resource.Kind, ID: resource.ID, Name: name})
	}
	return aliases, true
}

func selectionFlags(roots []pack.ResourceIdentity, custom bool) string {
	if !custom {
		return ""
	}
	flags := ""
	for _, root := range roots {
		flags += " --resource " + root.String()
	}
	return flags
}

// recordedProjectAliases keeps a surface's recorded aliases when install runs
// again without --alias, as global activation keeps its intent aliases.
func recordedProjectAliases(contract projectcontract.Store, projectRoot, packID string, surface pack.Surface) []receipt.SurfaceAlias {
	installation, err := LoadProjectInstallation(contract, projectRoot)
	if err != nil {
		return nil
	}
	pack, found := findProjectManifestPack(installation.Manifest.Packs, packID)
	if !found {
		return nil
	}
	for _, intent := range pack.SurfaceIntents {
		if intent.Surface == surface {
			return receipt.CloneAliases(intent.Aliases)
		}
	}
	return nil
}

// collisionResourceForTarget finds the selected resource whose binding on
// surface projects to target's basename.
func collisionResourceForTarget(p pack.Pack, surface pack.Surface, target string) (pack.ResourceIdentity, bool) {
	base := filepath.Base(target)
	for _, resource := range p.Resources {
		if resource.Kind != "skill" && resource.Kind != "agent" {
			continue
		}
		for _, binding := range resource.Bindings {
			if binding.Surface == surface && (binding.Name == base || binding.Name+filepath.Ext(base) == base) {
				return pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}, true
			}
		}
	}
	return pack.ResourceIdentity{}, false
}
