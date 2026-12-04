package lifecycle_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/surface/claude"
)

func claudePackResolver(packs map[string]pack.Pack) pack.IntentPackResolver {
	return func(_ context.Context, id, version string, _ pack.CatalogRef) (pack.Pack, error) {
		p, ok := packs[id+"@"+version]
		if !ok {
			p, ok = packs[id]
		}
		if !ok || p.Version != version {
			return pack.Pack{}, fmt.Errorf("Pack %s@%s is unavailable", id, version)
		}
		return p, nil
	}
}

func TestClaudeCompositionCapabilitiesArePackIdentityIndependentThroughProjectLifecycle(t *testing.T) {
	for _, packID := range []string{"synthetic-alpha", "synthetic-beta"} {
		t.Run(packID, func(t *testing.T) {
			bundle := t.TempDir()
			writeClaudeCompositionPack(t, bundle, packID, "1.0.0", "Original workflow.\n")
			catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
			if err != nil {
				t.Fatal(err)
			}
			project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
			adapter := claude.NewSurfaceAdapter(bundle, claude.NewCanonicalLayout(""), "", "", nil, nil)
			deps := lifecycle.Deps{Catalog: catalog}
			install, err := lifecycle.PreviewProjectInstall(context.Background(), deps, lifecycle.ProjectInstallRequest{PackID: packID, Surface: pack.SurfaceClaude, ProjectRoot: project, PackyHome: packyHome}, adapter)
			if err != nil || install.Disposition != lifecycle.ProjectInstallPreviewable {
				t.Fatalf("install = %#v, err=%v", install, err)
			}
			assertClaudeGuideFact(t, install.Selection.Resources)
			assertClaudeGuideFact(t, install.Lock.ResourceGraph.Resources)
			if len(install.Lock.Receipts) != 1 || !containsClaudeGuide(install.Lock.Receipts[0].Resources) {
				t.Fatalf("receipt resources = %#v", install.Lock.Receipts)
			}
			if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(catalog, nil, packyHome, adapter), install, projectinstall.Approve(install, false)); err != nil {
				t.Fatal(err)
			}
			assertClaudeCompositionProject(t, project, "Original workflow.\n")
			assertClaudeProjectVerified(t, project, packyHome, packID, adapter)

			updatedBundle := t.TempDir()
			writeClaudeCompositionPack(t, updatedBundle, packID, "1.0.1", "Updated workflow.\n")
			updatedCatalog, err := pack.DiscoverForDurableIntents(context.Background(), updatedBundle)
			if err != nil {
				t.Fatal(err)
			}
			updatedAdapter := claude.NewSurfaceAdapter(updatedBundle, claude.NewCanonicalLayout(""), "", "", nil, nil)
			updatedDeps := lifecycle.Deps{Catalog: updatedCatalog}
			update, err := lifecycle.PreviewProjectUpdate(context.Background(), updatedDeps, lifecycle.ProjectUpdateRequest{PackID: packID, Surface: pack.SurfaceClaude, ProjectRoot: project, PackyHome: packyHome}, updatedAdapter)
			if err != nil || update.Disposition != lifecycle.ProjectInstallPreviewable {
				t.Fatalf("update = %#v, err=%v", update, err)
			}
			if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(updatedCatalog, nil, packyHome, updatedAdapter), update, projectinstall.Approve(update, false)); err != nil {
				t.Fatal(err)
			}
			assertClaudeCompositionProject(t, project, "Updated workflow.\n")
			assertClaudeProjectVerified(t, project, packyHome, packID, updatedAdapter)

			agentPath := filepath.Join(project, ".claude", "agents", "reviewer.md")
			agentBytes, err := os.ReadFile(agentPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(agentPath, append(agentBytes, []byte("local drift\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
			blocked, err := lifecycle.PreviewProjectUninstall(context.Background(), lifecycle.ProjectUninstallRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, PackID: packID, Surface: pack.SurfaceClaude, ProjectRoot: project}, map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceClaude: updatedAdapter})
			if err != nil || blocked.Disposition != lifecycle.ProjectInstallBlocked {
				t.Fatalf("drifted uninstall = %#v, err=%v", blocked, err)
			}
			if err := os.WriteFile(agentPath, agentBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			uninstallDeps := projectUninstallDeps(nil, packyHome, map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceClaude: updatedAdapter})
			uninstall, err := projectinstall.PreviewUninstall(context.Background(), uninstallDeps, projectinstall.UninstallRequest{PackID: packID, Surface: pack.SurfaceClaude, ProjectRoot: project})
			if err != nil || uninstall.Disposition != lifecycle.ProjectInstallPreviewable {
				t.Fatalf("uninstall = %#v, err=%v", uninstall, err)
			}
			if _, err := projectinstall.ApplyUninstall(context.Background(), uninstallDeps, uninstall, projectinstall.ApproveUninstall(uninstall)); err != nil {
				t.Fatal(err)
			}
			for _, target := range []string{agentPath, filepath.Join(project, ".claude", "skills", "workflow"), filepath.Join(project, ".claude", "assets", "guide", "RESOURCE")} {
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Fatalf("safe removal retained %s: %v", target, err)
				}
			}
		})
	}
}

func TestClaudeCompositionCapabilitiesArePackIdentityIndependentThroughGlobalLifecycle(t *testing.T) {
	for _, packID := range []string{"synthetic-alpha", "synthetic-beta"} {
		t.Run(packID, func(t *testing.T) {
			bundle := t.TempDir()
			writeClaudeCompositionPack(t, bundle, packID, "1.0.0", "Original workflow.\n")
			catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
			if err != nil {
				t.Fatal(err)
			}
			oldPack := catalog.List()[0]
			root := t.TempDir()
			layout := claude.NewCanonicalLayout(root)
			store := receipt.NewMemoryActivationStore()
			ownership := claude.NewCapabilityPackOwnershipProvider(store, claudePackResolver(map[string]pack.Pack{packID: oldPack, packID + "@1.0.0": oldPack}), layout, bundle)
			adapter := claude.NewSurfaceAdapter(bundle, layout, filepath.Join(root, "state"), "claude", claudeCapabilityRunner{}, ownership)
			deps := lifecycle.Deps{Catalog: catalog, Receipts: store, Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceClaude: adapter}}

			activation, err := lifecycle.Preview(context.Background(), deps, lifecycle.ActivationRequest{PackID: packID, Surface: pack.SurfaceClaude, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
			if err != nil || !activation.Applicable() {
				t.Fatalf("activation = %#v, err=%v", activation.Blockers(), err)
			}
			assertClaudeGuideFact(t, activation.LifecycleContract().ResourceGraph.Resources)
			activated, err := lifecycle.Apply(context.Background(), deps, lifecycle.ApplyRequest{Plan: activation, Approvals: approvalsFor(t, deps, activation)})
			if err != nil || !activated.Verified {
				t.Fatalf("activation result = %#v, err=%v", activated, err)
			}
			assertClaudeGlobalVerified(t, deps, packID)
			controlled, err := lifecycle.PreviewControlledCheck(context.Background(), deps, lifecycle.ControlledCheckRequest{PackID: packID, Surface: pack.SurfaceClaude, PackyHome: t.TempDir()})
			if err != nil || !containsClaudeGuide(controlled.Resources) {
				t.Fatalf("controlled check resources = %#v, err=%v", controlled.Resources, err)
			}

			updatedBundle := t.TempDir()
			writeClaudeCompositionPack(t, updatedBundle, packID, "1.0.1", "Original workflow.\n")
			updatedCatalog, err := pack.DiscoverForDurableIntents(context.Background(), updatedBundle)
			if err != nil {
				t.Fatal(err)
			}
			newPack := updatedCatalog.List()[0]
			updatedOwnership := claude.NewCapabilityPackOwnershipProvider(store, claudePackResolver(map[string]pack.Pack{packID: newPack, packID + "@1.0.0": oldPack, packID + "@1.0.1": newPack}), layout, updatedBundle)
			updatedAdapter := claude.NewSurfaceAdapter(updatedBundle, layout, filepath.Join(root, "state"), "claude", claudeCapabilityRunner{}, updatedOwnership)
			updatedDeps := lifecycle.Deps{Catalog: updatedCatalog, Receipts: store, Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceClaude: updatedAdapter}}
			update, err := lifecycle.PreviewUpdate(context.Background(), updatedDeps, lifecycle.UpdateRequest{PackID: packID, Surface: pack.SurfaceClaude})
			if err != nil || !update.Applicable() {
				t.Fatalf("update = %#v, err=%v", update.Blockers(), err)
			}
			updated, err := lifecycle.Apply(context.Background(), updatedDeps, lifecycle.ApplyRequest{Plan: update, Approvals: approvalsFor(t, updatedDeps, update)})
			if err != nil || !updated.Verified {
				t.Fatalf("update result = %#v, err=%v", updated, err)
			}
			assertClaudeGlobalVerified(t, updatedDeps, packID)

			agentPath := filepath.Join(layout.AgentsDir, "reviewer.md")
			agentBytes, err := os.ReadFile(agentPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(agentPath, append(agentBytes, []byte("local drift\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
			blocked, err := lifecycle.PreviewDeactivate(context.Background(), updatedDeps, lifecycle.DeactivationRequest{PackID: packID, Surface: pack.SurfaceClaude})
			if err != nil || blocked.Applicable() || len(blocked.Blockers()) == 0 {
				t.Fatalf("drifted deactivation = %#v, err=%v", blocked.Blockers(), err)
			}
			if err := os.WriteFile(agentPath, agentBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			deactivation, err := lifecycle.PreviewDeactivate(context.Background(), updatedDeps, lifecycle.DeactivationRequest{PackID: packID, Surface: pack.SurfaceClaude})
			if err != nil || !deactivation.Applicable() {
				t.Fatalf("deactivation = %#v, err=%v", deactivation.Blockers(), err)
			}
			deactivated, err := lifecycle.Apply(context.Background(), updatedDeps, lifecycle.ApplyRequest{Plan: deactivation, Approvals: approvalsFor(t, updatedDeps, deactivation)})
			if err != nil || !deactivated.Verified {
				t.Fatalf("deactivation result = %#v, err=%v", deactivated, err)
			}
			for _, target := range []string{agentPath, filepath.Join(layout.SkillsDir, "workflow")} {
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Fatalf("safe deactivation retained %s: %v", target, err)
				}
			}
		})
	}
}

type claudeCapabilityRunner struct{}

func (claudeCapabilityRunner) Run(context.Context, claude.Command) claude.Result {
	return claude.Result{Stdout: claude.MinimumSupportedVersion}
}

func assertClaudeGlobalVerified(t *testing.T, deps lifecycle.Deps, packID string) {
	t.Helper()
	status, err := lifecycle.Status(context.Background(), deps, lifecycle.StatusRequest{PackID: packID, Surface: pack.SurfaceClaude})
	if err != nil || len(status.Entries) != 1 || status.Entries[0].Projections.Verified == 0 || status.Entries[0].Projections.Missing != 0 || status.Entries[0].Projections.Drifted != 0 || status.Entries[0].Projections.Ambiguous != 0 || status.Entries[0].Projections.Unmanaged != 0 {
		t.Fatalf("global status = %#v, err=%v", status, err)
	}
	found := false
	for _, resource := range status.Entries[0].ResourceSelections {
		if resource.Resource == (pack.ResourceIdentity{Kind: "asset", ID: "guide"}) {
			found = resource.Selected && resource.Role == pack.ResourceRoleAsset && validClaudeGuideChain(resource.DependencyChain)
		}
	}
	if !found {
		t.Fatalf("global resource selections = %#v", status.Entries[0].ResourceSelections)
	}
}

func assertClaudeGuideFact(t *testing.T, facts []pack.ResourceClosureFact) {
	t.Helper()
	for _, fact := range facts {
		if fact.Resource == (pack.ResourceIdentity{Kind: "asset", ID: "guide"}) {
			if fact.Role != pack.ResourceRoleAsset || !validClaudeGuideChain(fact.DependencyChain) {
				t.Fatalf("guide fact = %#v", fact)
			}
			return
		}
	}
	t.Fatalf("guide asset missing from closure: %#v", facts)
}

func containsClaudeGuide(resources []pack.ResourceIdentity) bool {
	for _, resource := range resources {
		if resource == (pack.ResourceIdentity{Kind: "asset", ID: "guide"}) {
			return true
		}
	}
	return false
}

func validClaudeGuideChain(chain []pack.ResourceIdentity) bool {
	return len(chain) == 2 &&
		chain[0] == (pack.ResourceIdentity{Kind: "skill", ID: "workflow"}) &&
		chain[1] == (pack.ResourceIdentity{Kind: "asset", ID: "guide"})
}

func assertClaudeProjectVerified(t *testing.T, project, packyHome, packID string, adapter lifecycle.SurfaceAdapter) {
	t.Helper()
	status, err := lifecycle.InspectProjectStatus(context.Background(), lifecycle.ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, ProjectRoot: project, PackID: packID, Surface: pack.SurfaceClaude, RequireInstalled: true, PackyHome: packyHome, Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceClaude: adapter}})
	if err != nil || len(status.Packs) != 1 || status.Packs[0].Installation != lifecycle.ProjectInstallationInstalled {
		t.Fatalf("status = %#v, err=%v", status, err)
	}
	for _, projection := range status.Packs[0].Projections {
		if projection.Health != "verified" {
			t.Fatalf("projection = %#v", projection)
		}
	}
}

func assertClaudeCompositionProject(t *testing.T, project, workflow string) {
	t.Helper()
	for path, want := range map[string]string{
		filepath.Join(project, ".claude", "skills", "workflow", "SKILL.md"):               workflow,
		filepath.Join(project, ".claude", "skills", "workflow", "references", "guide.md"): "Reviewed guide.\n",
	} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, err=%v", path, data, err)
		}
	}
	agent, err := os.ReadFile(filepath.Join(project, ".claude", "agents", "reviewer.md"))
	if err != nil || !strings.Contains(string(agent), "name: reviewer\n") || !strings.Contains(string(agent), "skills:\n  - workflow\n") || !strings.Contains(string(agent), "## Packy authority contract") {
		t.Fatalf("agent = %q, err=%v", agent, err)
	}
}

func writeClaudeCompositionPack(t *testing.T, bundle, packID, version, workflow string) {
	t.Helper()
	packDir := filepath.Join(bundle, "packs", packID)
	for path, content := range map[string]string{
		"agents/reviewer.md":       "---\nname: reviewer\ndescription: Review changes\n---\n\n# Reviewer\n",
		"references/guide.md":      "Reviewed guide.\n",
		"skills/workflow/SKILL.md": workflow,
	} {
		target := filepath.Join(packDir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(packDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{
  "schema_version": 3,
  "id": %q,
  "version": %q,
  "description": "Synthetic Claude composition",
  "selectable": true,
  "surfaces": ["claude"],
  "readiness_obligations": ["runtime-usability", "surface-authorization"],
  "external_requirements": [],
  "origins": [],
  "resources": [
    {
      "kind": "agent", "id": "reviewer", "source": "agents/reviewer.md", "description": "Reviews changes", "mode": "subagent",
      "tools": [], "permissions": [], "requires": ["skill:workflow"], "conflicts": [],
      "bindings": [{"surface":"claude","projection":"agent","client_projection":{"client":"claude","scopes":["global","project"]},"name":"reviewer","invocation":"@reviewer","mode":"native","sharing":"exclusive","capabilities":[{"type":"claude-agent-document","claude_agent_document":{"skills":[{"kind":"skill","id":"workflow"}],"authority":{"permission_mode":"default","authorities":[]}}}]}],
      "surface_exclusions": []
    },
    {
      "kind": "asset", "id": "guide", "source": "references/guide.md", "description": "Reviewed guide",
      "requires": [], "conflicts": [], "bindings": [], "surface_exclusions": []
    },
    {
      "kind": "skill", "id": "workflow", "source": "skills/workflow", "description": "Workflow",
      "requires": [], "conflicts": [],
      "bindings": [{"surface":"claude","projection":"skill","name":"workflow","invocation":"/workflow","mode":"native","sharing":"exclusive","capabilities":[{"type":"claude-composite-skill","claude_composite_skill":{"dependencies":[],"references":[{"kind":"asset","id":"guide"}]}}]}],
      "surface_exclusions": []
    }
  ]
}`, packID, version)
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
}
