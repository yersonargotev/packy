package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestRequiredRoleClientAndScopeRejectBeforeObservationOrMutation(t *testing.T) {
	p := pack.Pack{ID: "workflow", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{Kind: "agent", ID: "reviewer", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "agent", Name: "reviewer", ClientProjection: &pack.ClientProjection{Client: "codex", Scopes: []string{"global"}}}}},
		{Kind: "skill", ID: "review", Requires: []string{"agent:reviewer"}, Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "review"}}},
	}}
	for _, client := range []string{"", "claude", "codex"} {
		t.Run(client, func(t *testing.T) {
			adapter := &fakeSurfaceAdapter{}
			store := &fakeActivationStore{}
			deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
			selection := pack.ResourceSelection{Mode: pack.SelectionCustom, Client: client, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "review"}}}
			project, home := t.TempDir(), t.TempDir()
			var err error
			if client == "codex" {
				_, err = PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: home, Selection: selection}, adapter)
			} else {
				_, err = Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: selection})
			}
			if err == nil || (!strings.Contains(err.Error(), "client") && !strings.Contains(err.Error(), "project Codex roles")) {
				t.Fatalf("unsupported client/scope accepted: %v", err)
			}
			if adapter.inspectCalls != 0 || len(adapter.applied) != 0 || len(store.saves) != 0 {
				t.Fatal("unsupported selection reached surface or wrote state")
			}
			for _, root := range []string{project, home} {
				entries, err := os.ReadDir(root)
				if err != nil || len(entries) != 0 {
					t.Fatalf("unsupported selection wrote %s: %v %v", root, entries, err)
				}
			}
		})
	}
}

func TestOfflineAgentsRoleReceiptRequiresExplicitClient(t *testing.T) {
	deps, store, adapter := receiptStatusFixture(t, func(state *receipt.ActivationState) {
		state.Intent.Selection = pack.ResourceSelection{Mode: pack.SelectionAll}
		state.Intent.Resources = []pack.ResourceIdentity{{Kind: "agent", ID: "reviewer"}}
		state.Ownership[0].ProjectionID = "agent:reviewer"
		state.Ownership[0].ID = "surface:agents:agent:reviewer"
	}, nil)
	_, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents})
	if err == nil || !strings.Contains(err.Error(), "invalid identity, selection") {
		t.Fatalf("role receipt without client accepted: %v", err)
	}
	if adapter.inspectCalls != 0 || len(store.saves) != 0 {
		t.Fatal("invalid receipt was observed or rewritten")
	}
	store.state.Intent.Selection.Client = "codex"
	if _, err := Status(context.Background(), deps, StatusRequest{PackID: "changing", Surface: pack.SurfaceAgents}); err != nil {
		t.Fatalf("otherwise identical explicit-client receipt rejected: %v", err)
	}
}

func TestAgentsInstructionSelectionRequiresProjectScope(t *testing.T) {
	p := pack.Pack{ID: "guidance", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "instruction", ID: "guide", Source: "guide.md", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "instruction", Name: "guide"}}}}}
	adapter := &fakeSurfaceAdapter{}
	store := &fakeActivationStore{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
	_, err := Preview(context.Background(), deps, ActivationRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err == nil || !strings.Contains(err.Error(), "project-only") {
		t.Fatalf("global instructions accepted: %v", err)
	}
	if adapter.inspectCalls != 0 || len(store.saves) != 0 {
		t.Fatal("global instructions reached surface or wrote state")
	}
	project := t.TempDir()
	adapter.inspect = func(transition SurfaceTransition) SurfaceInspection {
		if transition.ProjectRoot != project {
			t.Fatal("lost project scope")
		}
		return SurfaceInspection{Revision: "project", Projections: []ObservedProjection{{ID: "instruction:guide", Goal: ProjectionPresent, DesiredFingerprint: "guide", Action: ProjectionAction{ID: "instruction:guide", Kind: ActionInstructionFile, Surface: pack.SurfaceAgents, Target: filepath.Join(project, "AGENTS.md"), Content: "reviewed guidance", FileMode: 0644, PreviewOnly: true}}}}
	}
	preview, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: t.TempDir(), Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}, adapter)
	if err != nil || preview.Disposition != ProjectInstallPreviewable || adapter.inspectCalls == 0 {
		t.Fatalf("project instruction selection rejected: %+v %v", preview, err)
	}
}
