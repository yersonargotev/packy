package capabilitypack

import "sort"

// ResourceInventoryRole describes how a resource contributes to a Pack,
// independently of any lifecycle selection or host projection.
type ResourceInventoryRole string

// DescriptiveResource is the domain-owned discovery contract for one Pack
// resource. Dependencies and notices contain direct manifest relationships.
type DescriptiveResource struct {
	Resource     ResourceIdentity      `json:"resource"`
	Description  string                `json:"description"`
	Role         ResourceInventoryRole `json:"role"`
	Dependencies []ResourceIdentity    `json:"dependencies"`
	Notices      []ResourceIdentity    `json:"notices"`
}

func descriptiveResourceInventory(pack Pack) []DescriptiveResource {
	resources := make([]DescriptiveResource, 0, len(pack.Resources))
	for _, resource := range pack.Resources {
		role := ResourceInventoryRoleOperational
		switch resource.Kind {
		case "asset":
			role = ResourceInventoryRoleSupporting
		case "notice":
			role = ResourceInventoryRoleNotice
		}
		dependencies := ResourceIdentities(resource.Requires)
		notices := ResourceIdentities(resource.Notices)
		sort.Slice(dependencies, func(i, j int) bool { return dependencies[i].String() < dependencies[j].String() })
		sort.Slice(notices, func(i, j int) bool { return notices[i].String() < notices[j].String() })
		resources = append(resources, DescriptiveResource{
			Resource:     ResourceIdentity{Kind: resource.Kind, ID: resource.ID},
			Description:  resource.Description,
			Role:         role,
			Dependencies: dependencies,
			Notices:      notices,
		})
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].Resource.String() < resources[j].Resource.String() })
	return resources
}

const (
	ResourceInventoryRoleOperational ResourceInventoryRole = "operational"
	ResourceInventoryRoleSupporting  ResourceInventoryRole = "supporting"
	ResourceInventoryRoleNotice      ResourceInventoryRole = "notice"
)
