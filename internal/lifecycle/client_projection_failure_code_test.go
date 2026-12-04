package lifecycle

import (
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestClientValidationErrorsDeclareFailureCodes(t *testing.T) {
	codexRole := pack.Resource{Kind: "agent", ID: "reviewer", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "agent", Name: "reviewer", ClientProjection: &pack.ClientProjection{Client: "codex", Scopes: []string{"global"}}}}}
	claudeRole := pack.Resource{Kind: "agent", ID: "reviewer", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: "reviewer", ClientProjection: &pack.ClientProjection{Client: "claude", Scopes: []string{"project"}}}}}
	unreviewedRole := pack.Resource{Kind: "agent", ID: "reviewer", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "agent", Name: "reviewer"}}}
	instruction := pack.Resource{Kind: "instruction", ID: "guide", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "instruction", Name: "guide"}}}
	skill := pack.Resource{Kind: "skill", ID: "review", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "review"}}}
	p := func(resources ...pack.Resource) pack.Pack {
		return pack.Pack{ID: "workflow", Version: "1.0.0", Resources: resources}
	}
	for name, test := range map[string]struct {
		pack    pack.Pack
		client  string
		surface pack.Surface
		scope   string
		want    failurecode.Code
	}{
		"client on claude":             {p(claudeRole), "claude", pack.SurfaceClaude, "global", failurecode.UnsupportedSurface},
		"client at project scope":      {p(codexRole), "codex", pack.SurfaceAgents, "project", failurecode.InvalidArguments},
		"client without a native role": {p(skill), "codex", pack.SurfaceAgents, "global", failurecode.InvalidArguments},
		"global instructions":          {p(instruction), "", pack.SurfaceAgents, "global", failurecode.IncompatibleResource},
		"unreviewed role projection":   {p(unreviewedRole), "codex", pack.SurfaceAgents, "global", failurecode.IncompatibleResource},
		"claude role scope":            {p(claudeRole), "", pack.SurfaceClaude, "global", failurecode.IncompatibleResource},
		"project codex role":           {p(codexRole), "", pack.SurfaceAgents, "project", failurecode.IncompatibleResource},
		"codex role without client":    {p(codexRole), "", pack.SurfaceAgents, "global", failurecode.IncompatibleResource},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateSelectedClient(test.pack, pack.ResourceSelection{Mode: pack.SelectionAll, Client: test.client}, test.surface, test.scope)
			if err == nil {
				t.Fatal("selection accepted")
			}
			if got := failurecode.Of(err); got != test.want {
				t.Fatalf("Of(%q) = %q, want %q", err, got, test.want)
			}
		})
	}
	for name, test := range map[string]struct {
		receipt receipt.InstalledPackReceipt
		scope   string
	}{
		"client on claude":             {receipt.InstalledPackReceipt{Surface: pack.SurfaceClaude, Selection: pack.ResourceSelection{Client: "claude"}}, "global"},
		"project client":               {receipt.InstalledPackReceipt{Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Client: "codex"}}, "project"},
		"retired kind":                 {receipt.InstalledPackReceipt{Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{{Kind: "command", ID: "old"}}}, "global"},
		"role without codex client":    {receipt.InstalledPackReceipt{Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{{Kind: "agent", ID: "reviewer"}}}, "global"},
		"global instruction":           {receipt.InstalledPackReceipt{Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{{Kind: "instruction", ID: "guide"}}}, "global"},
		"client without a native role": {receipt.InstalledPackReceipt{Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Client: "codex"}, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "review"}}}, "global"},
	} {
		t.Run("receipt "+name, func(t *testing.T) {
			err := receipt.ValidateReceiptClient(test.receipt, test.scope)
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
	_, err := pack.CanonicalSelection(pack.ResourceSelection{Client: "claude"})
	if got := failurecode.Of(err); got != failurecode.InvalidArguments {
		t.Fatalf("Of(%v) = %q, want %q", err, got, failurecode.InvalidArguments)
	}
}
