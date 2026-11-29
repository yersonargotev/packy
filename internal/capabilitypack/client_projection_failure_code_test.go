package capabilitypack

import (
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
)

func TestClientValidationErrorsDeclareFailureCodes(t *testing.T) {
	codexRole := Resource{Kind: "agent", ID: "reviewer", Bindings: []Binding{{Surface: SurfaceAgents, Projection: "agent", Name: "reviewer", ClientProjection: &ClientProjection{Client: "codex", Scopes: []string{"global"}}}}}
	claudeRole := Resource{Kind: "agent", ID: "reviewer", Bindings: []Binding{{Surface: SurfaceClaude, Projection: "agent", Name: "reviewer", ClientProjection: &ClientProjection{Client: "claude", Scopes: []string{"project"}}}}}
	unreviewedRole := Resource{Kind: "agent", ID: "reviewer", Bindings: []Binding{{Surface: SurfaceAgents, Projection: "agent", Name: "reviewer"}}}
	instruction := Resource{Kind: "instruction", ID: "guide", Bindings: []Binding{{Surface: SurfaceAgents, Projection: "instruction", Name: "guide"}}}
	skill := Resource{Kind: "skill", ID: "review", Bindings: []Binding{{Surface: SurfaceAgents, Projection: "skill", Name: "review"}}}
	pack := func(resources ...Resource) Pack { return Pack{ID: "workflow", Version: "1.0.0", Resources: resources} }
	for name, test := range map[string]struct {
		pack    Pack
		client  string
		surface Surface
		scope   string
		want    failurecode.Code
	}{
		"client on claude":             {pack(claudeRole), "claude", SurfaceClaude, "global", failurecode.UnsupportedSurface},
		"client at project scope":      {pack(codexRole), "codex", SurfaceAgents, "project", failurecode.InvalidArguments},
		"client without a native role": {pack(skill), "codex", SurfaceAgents, "global", failurecode.InvalidArguments},
		"global instructions":          {pack(instruction), "", SurfaceAgents, "global", failurecode.IncompatibleResource},
		"unreviewed role projection":   {pack(unreviewedRole), "codex", SurfaceAgents, "global", failurecode.IncompatibleResource},
		"claude role scope":            {pack(claudeRole), "", SurfaceClaude, "global", failurecode.IncompatibleResource},
		"project codex role":           {pack(codexRole), "", SurfaceAgents, "project", failurecode.IncompatibleResource},
		"codex role without client":    {pack(codexRole), "", SurfaceAgents, "global", failurecode.IncompatibleResource},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateSelectedClient(test.pack, ResourceSelection{Mode: SelectionAll, Client: test.client}, test.surface, test.scope)
			if err == nil {
				t.Fatal("selection accepted")
			}
			if got := failurecode.Of(err); got != test.want {
				t.Fatalf("Of(%q) = %q, want %q", err, got, test.want)
			}
		})
	}
	for name, test := range map[string]struct {
		receipt installedPackReceipt
		scope   string
	}{
		"client on claude":             {installedPackReceipt{Surface: SurfaceClaude, Selection: ResourceSelection{Client: "claude"}}, "global"},
		"project client":               {installedPackReceipt{Surface: SurfaceAgents, Selection: ResourceSelection{Client: "codex"}}, "project"},
		"retired kind":                 {installedPackReceipt{Surface: SurfaceAgents, Resources: []ResourceIdentity{{Kind: "command", ID: "old"}}}, "global"},
		"role without codex client":    {installedPackReceipt{Surface: SurfaceAgents, Resources: []ResourceIdentity{{Kind: "agent", ID: "reviewer"}}}, "global"},
		"global instruction":           {installedPackReceipt{Surface: SurfaceAgents, Resources: []ResourceIdentity{{Kind: "instruction", ID: "guide"}}}, "global"},
		"client without a native role": {installedPackReceipt{Surface: SurfaceAgents, Selection: ResourceSelection{Client: "codex"}, Resources: []ResourceIdentity{{Kind: "skill", ID: "review"}}}, "global"},
	} {
		t.Run("receipt "+name, func(t *testing.T) {
			err := validateReceiptClient(test.receipt, test.scope)
			if err == nil {
				t.Fatal("receipt accepted")
			}
			if got := failurecode.Of(err); got != failurecode.IncompatibleResource {
				t.Fatalf("Of(%q) = %q, want %q", err, got, failurecode.IncompatibleResource)
			}
		})
	}
}

func TestUnsupportedSelectedClientIsInvalidArguments(t *testing.T) {
	_, err := canonicalSelection(ResourceSelection{Client: "claude"})
	if got := failurecode.Of(err); got != failurecode.InvalidArguments {
		t.Fatalf("Of(%v) = %q, want %q", err, got, failurecode.InvalidArguments)
	}
}
