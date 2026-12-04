package capabilitypack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/projectcontract"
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
func newCollisionRemediation(verb string, pack Pack, surface Surface, selection ResourceSelection, aliases []SurfaceAlias, colliding map[ResourceIdentity]string) (collisionRemediation, bool) {
	if len(colliding) == 0 {
		return collisionRemediation{}, false
	}
	resources := make([]ResourceIdentity, 0, len(colliding))
	for resource := range colliding {
		resources = append(resources, resource)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].String() < resources[j].String() })
	command := fmt.Sprintf("packy %s %s --surface %s", verb, pack.ID, surface)
	if added, ok := freeCollisionAliases(pack, surface, resources, colliding); ok {
		byIdentity := map[string]SurfaceAlias{}
		for _, alias := range aliases {
			byIdentity[alias.Kind+":"+alias.ID] = alias
		}
		renamed := make([]string, 0, len(added))
		for _, alias := range added {
			byIdentity[alias.Kind+":"+alias.ID] = alias
			renamed = append(renamed, fmt.Sprintf("%s:%s as %s", alias.Kind, alias.ID, alias.Name))
		}
		merged := make([]SurfaceAlias, 0, len(byIdentity))
		for _, alias := range byIdentity {
			merged = append(merged, alias)
		}
		if err := canonicalizeAliases(&merged); err != nil {
			return collisionRemediation{}, false
		}
		command += selectionFlags(selection.Roots, selection.Mode == SelectionCustom)
		for _, alias := range merged {
			command += fmt.Sprintf(" --alias %s:%s=%s", alias.Kind, alias.ID, alias.Name)
		}
		return collisionRemediation{Command: command, Summary: "install " + strings.Join(renamed, ", ")}, true
	}
	roots := []ResourceIdentity{}
	excluded := map[ResourceIdentity]bool{}
	for _, fact := range ResourceGraphForSurface(pack, selection, surface, false).Resources {
		if fact.Role != ResourceRoleRoot {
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
func freeCollisionAliases(pack Pack, surface Surface, resources []ResourceIdentity, colliding map[ResourceIdentity]string) ([]SurfaceAlias, bool) {
	taken := map[string]bool{}
	for _, resource := range pack.Resources {
		for _, binding := range resource.Bindings {
			if binding.Surface == surface {
				taken[resource.Kind+":"+binding.Name] = true
			}
		}
	}
	aliases := make([]SurfaceAlias, 0, len(resources))
	for _, resource := range resources {
		name := pack.ID + "-" + resource.ID
		if (resource.Kind != "skill" && resource.Kind != "agent") || len(name) > 64 || !idPattern.MatchString(name) || taken[resource.Kind+":"+name] {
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
		aliases = append(aliases, SurfaceAlias{Kind: resource.Kind, ID: resource.ID, Name: name})
	}
	return aliases, true
}

func selectionFlags(roots []ResourceIdentity, custom bool) string {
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
func recordedProjectAliases(contract projectcontract.Store, projectRoot, packID string, surface Surface) []SurfaceAlias {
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
			return cloneAliases(intent.Aliases)
		}
	}
	return nil
}

// collisionResourceForTarget finds the selected resource whose binding on
// surface projects to target's basename.
func collisionResourceForTarget(pack Pack, surface Surface, target string) (ResourceIdentity, bool) {
	base := filepath.Base(target)
	for _, resource := range pack.Resources {
		if resource.Kind != "skill" && resource.Kind != "agent" {
			continue
		}
		for _, binding := range resource.Bindings {
			if binding.Surface == surface && (binding.Name == base || binding.Name+filepath.Ext(base) == base) {
				return ResourceIdentity{Kind: resource.Kind, ID: resource.ID}, true
			}
		}
	}
	return ResourceIdentity{}, false
}
