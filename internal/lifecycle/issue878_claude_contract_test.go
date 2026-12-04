package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
)

func TestClaudeRetiredResourcesFailCatalogAdmission(t *testing.T) {
	for _, kind := range []string{"mcp_server", "lifecycle", "command"} {
		t.Run(kind, func(t *testing.T) {
			fixture := testsupport.CapabilityRich("retired-contract")
			root := t.TempDir()
			if err := fixture.WriteCatalog(root); err != nil {
				t.Fatal(err)
			}
			packRoot := filepath.Join(root, "packs", fixture.ID())
			path := filepath.Join(packRoot, "pack.json")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			resource := manifest["resources"].([]any)[0].(map[string]any)
			resource["kind"] = kind
			data, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := pack.LoadCurrentManifest(path, packRoot, false); err == nil || !strings.Contains(err.Error(), "unsupported resource kind") {
				t.Fatalf("retired %s admitted: %v", kind, err)
			}
		})
	}
}

func TestRequiredClaudeRoleScopeFailsBeforeObservation(t *testing.T) {
	p := pack.Pack{ID: "workflow", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceClaude}, Resources: []pack.Resource{
		{Kind: "agent", ID: "reviewer", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: "reviewer", ClientProjection: &pack.ClientProjection{Client: "claude", Scopes: []string{"global"}}}}},
		{Kind: "skill", ID: "review", Requires: []string{"agent:reviewer"}, Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "review"}}},
	}}
	adapter := &fakeSurfaceAdapter{}
	store := &fakeActivationStore{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceClaude: adapter}}
	project, home := t.TempDir(), t.TempDir()
	_, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceClaude, ProjectRoot: project, PackyHome: home, Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{{Kind: "skill", ID: "review"}}}}, adapter)
	if err == nil || !strings.Contains(err.Error(), "does not support project scope") {
		t.Fatalf("unsupported scope accepted: %v", err)
	}
	if adapter.inspectCalls != 0 || len(adapter.applied) != 0 || len(store.saves) != 0 {
		t.Fatal("unsupported role reached adapter or state mutation")
	}
	for _, root := range []string{project, home} {
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Fatalf("unsupported scope wrote files: %v %v", entries, err)
		}
	}
}
