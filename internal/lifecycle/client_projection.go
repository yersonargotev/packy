package lifecycle

import (
	"fmt"
	"slices"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
)

// validateSelectedClient runs before any surface observation or mutation. A
// required native role cannot be silently dropped from the selected closure.
func validateSelectedClient(p pack.Pack, selection pack.ResourceSelection, surface pack.Surface, scope string) error {
	if selection.Client != "" && surface != pack.SurfaceAgents {
		return failurecode.Error{Code: failurecode.UnsupportedSurface, Message: fmt.Sprintf("client selection %q is unsupported on %s", selection.Client, surface)}
	}
	if selection.Client != "" && scope != "global" {
		return failurecode.Error{Code: failurecode.InvalidArguments, Message: "client selection is supported only for reviewed native roles at global scope"}
	}
	if selection.Client != "" && !hasSelectedRole(p, surface) {
		return failurecode.Error{Code: failurecode.InvalidArguments, Message: "client selection requires a selected reviewed native role; shared skills do not target a runtime client"}
	}
	for _, resource := range p.Resources {
		for _, binding := range resource.Bindings {
			if binding.Surface != surface {
				continue
			}
			if surface == pack.SurfaceAgents && resource.Kind == "instruction" && scope != "project" {
				return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("Agents instructions are project-only; install %s in a project or select only skills and reviewed roles", resource.ID)}
			}
			if resource.Kind != "agent" {
				continue
			}
			if err := pack.ValidateClientProjection(resource.Kind, binding); err != nil {
				return failurecode.Wrap(failurecode.IncompatibleResource, err)
			}
			projection := binding.ClientProjection
			if surface == pack.SurfaceClaude {
				if !slices.Contains(projection.Scopes, scope) {
					return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("required role %s targets client claude but does not support %s scope", resource.ID, scope)}
				}
				continue
			}
			if scope != "global" {
				return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("required role %s targets codex at global scope; project Codex roles are unsupported", resource.ID)}
			}
			if selection.Client != projection.Client {
				return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("required role %s targets client %s at %s scope; explicitly select --client %s", resource.ID, projection.Client, scope, projection.Client)}
			}
		}
	}
	return nil
}

func hasSelectedRole(p pack.Pack, surface pack.Surface) bool {
	if surface != pack.SurfaceAgents {
		return false
	}
	for _, resource := range p.Resources {
		if resource.Kind == "agent" && pack.ResourceHasSurfaceBinding(resource, surface) {
			return true
		}
	}
	return false
}

func cloneClientProjection(projection *pack.ClientProjection) *pack.ClientProjection {
	if projection == nil {
		return nil
	}
	return &pack.ClientProjection{Client: projection.Client, Scopes: append([]string{}, projection.Scopes...)}
}
