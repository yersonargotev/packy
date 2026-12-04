package capabilitypack

import (
	"encoding/json"
	"sort"
)

type ResourceRole string

// ResourceClosureFact is the canonical portable explanation of why a resource
// participates in an operation. DependencyChain runs from an explicit root to
// Resource and is empty only for unselected inventory.
type ResourceClosureFact struct {
	Resource        ResourceIdentity   `json:"resource"`
	Role            ResourceRole       `json:"role"`
	DependencyChain []ResourceIdentity `json:"dependency_chain"`
	Requires        []ResourceIdentity `json:"requires"`
	Notices         []ResourceIdentity `json:"notices"`
}

type ResourceGraph struct {
	Resources []ResourceClosureFact `json:"resources"`
}

func (graph ResourceGraph) MarshalJSON() ([]byte, error) {
	resources := graph.Resources
	if resources == nil {
		resources = []ResourceClosureFact{}
	}
	return json.Marshal(struct {
		Resources []ResourceClosureFact `json:"resources"`
	}{Resources: resources})
}

func resourceIdentities(values []string) []ResourceIdentity {
	result := make([]ResourceIdentity, 0, len(values))
	for _, value := range values {
		if identity, err := ParseResourceIdentity(value); err == nil {
			result = append(result, identity)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].String() < result[j].String() })
	return result
}

func identityChainLess(a, b []ResourceIdentity) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i].String() != b[i].String() {
			return a[i].String() < b[i].String()
		}
	}
	return len(a) < len(b)
}

func sortedUnique(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

const (
	ResourceRoleRoot       ResourceRole = "root"
	ResourceRoleDependency ResourceRole = "dependency"
	ResourceRoleAsset      ResourceRole = "asset"
	ResourceRoleNotice     ResourceRole = "notice"
	ResourceRoleUnselected ResourceRole = "unselected"
)
