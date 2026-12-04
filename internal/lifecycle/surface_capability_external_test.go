package lifecycle_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

// testObservedAt is the fixed injected-clock instant of test inspections.
var testObservedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

func TestProjectInstructionCapabilityIsPackIdentityIndependent(t *testing.T) {
	for _, surface := range []pack.Surface{pack.SurfaceAgents} {
		t.Run(string(surface), func(t *testing.T) {
			bundle := t.TempDir()
			for _, packID := range []string{"synthetic-alpha", "synthetic-beta"} {
				writeProjectInstructionPack(t, bundle, packID, surface)
			}
			catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
			if err != nil {
				t.Fatal(err)
			}
			for _, packID := range []string{"synthetic-alpha", "synthetic-beta"} {
				deps := lifecycle.Deps{Catalog: catalog}
				project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
				if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("# Foreign guidance\n"), 0o640); err != nil {
					t.Fatal(err)
				}
				adapter := projectInstructionAdapter(t, bundle, surface)
				preview, err := lifecycle.PreviewProjectInstall(context.Background(), deps, lifecycle.ProjectInstallRequest{PackID: packID, Surface: surface, ProjectRoot: project, PackyHome: packyHome}, adapter)
				if err != nil {
					t.Fatal(err)
				}
				if preview.Disposition != lifecycle.ProjectInstallPreviewable {
					t.Fatalf("%s install disposition = %s, blockers = %#v", packID, preview.Disposition, preview.Blockers)
				}
				if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(catalog, nil, packyHome, adapter), preview, projectinstall.Approve(preview, false)); err != nil {
					t.Fatal(err)
				}
				status, err := lifecycle.InspectProjectStatus(context.Background(), lifecycle.ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, ProjectRoot: project, PackID: packID, Surface: surface, RequireInstalled: true, PackyHome: packyHome, Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{surface: adapter}})
				if err != nil {
					t.Fatal(err)
				}
				if len(status.Packs) != 1 || status.Packs[0].Installation != lifecycle.ProjectInstallationInstalled {
					t.Fatalf("%s status = %#v", packID, status)
				}
				for _, projection := range status.Packs[0].Projections {
					if projection.Health != "verified" {
						t.Fatalf("%s projection status = %#v", packID, projection)
					}
				}

				assertProjectInstructionContribution(t, project, packID, true)
				updatedBundle := t.TempDir()
				if err := os.CopyFS(updatedBundle, os.DirFS(bundle)); err != nil {
					t.Fatal(err)
				}
				manifestPath := filepath.Join(updatedBundle, "packs", packID, "pack.json")
				manifest, err := os.ReadFile(manifestPath)
				if err != nil {
					t.Fatal(err)
				}
				advanced := strings.Replace(string(manifest), `"version": "1.0.0"`, `"version": "1.0.1"`, 1)
				if advanced == string(manifest) {
					t.Fatal("synthetic project-instruction version did not advance")
				}
				if err := os.WriteFile(manifestPath, []byte(advanced), 0o600); err != nil {
					t.Fatal(err)
				}
				currentGuidance := "Updated shared project guidance from " + packID + "."
				if err := os.WriteFile(filepath.Join(updatedBundle, "packs", packID, "instructions", packID+".md"), []byte(currentGuidance+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				updatedCatalog, err := pack.DiscoverForDurableIntents(context.Background(), updatedBundle)
				if err != nil {
					t.Fatal(err)
				}
				adapter = projectInstructionAdapter(t, updatedBundle, surface)
				deps = lifecycle.Deps{Catalog: updatedCatalog}
				update, err := lifecycle.PreviewProjectUpdate(context.Background(), deps, lifecycle.ProjectUpdateRequest{PackID: packID, Surface: surface, ProjectRoot: project, PackyHome: packyHome}, adapter)
				if err != nil || update.Disposition != lifecycle.ProjectInstallPreviewable {
					t.Fatalf("%s update = %#v, err=%v", packID, update, err)
				}
				if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(updatedCatalog, nil, packyHome, adapter), update, projectinstall.Approve(update, false)); err != nil {
					t.Fatal(err)
				}
				updatedDocument, err := os.ReadFile(filepath.Join(project, "AGENTS.md"))
				if err != nil || !strings.Contains(string(updatedDocument), currentGuidance) {
					t.Fatalf("%s updated project instruction = %q, err=%v", packID, updatedDocument, err)
				}

				agentsPath := filepath.Join(project, "AGENTS.md")
				installedDocument, err := os.ReadFile(agentsPath)
				if err != nil {
					t.Fatal(err)
				}
				drifted := strings.Replace(string(installedDocument), currentGuidance, "Locally changed guidance.", 1)
				if err := os.WriteFile(agentsPath, []byte(drifted), 0o640); err != nil {
					t.Fatal(err)
				}
				blocked, err := lifecycle.PreviewProjectUninstall(context.Background(), lifecycle.ProjectUninstallRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, PackID: packID, Surface: surface, ProjectRoot: project}, map[pack.Surface]lifecycle.SurfaceAdapter{surface: adapter})
				if err != nil {
					t.Fatal(err)
				}
				if blocked.Disposition != lifecycle.ProjectInstallBlocked || len(blocked.Blockers) == 0 {
					t.Fatalf("drifted removal = %#v", blocked)
				}
				if err := os.WriteFile(agentsPath, installedDocument, 0o640); err != nil {
					t.Fatal(err)
				}
				uninstallProjectInstructionPack(t, project, packyHome, packID, surface, adapter)
				assertProjectInstructionContribution(t, project, packID, false)
			}
		})
	}
}

func approvalsFor(t *testing.T, deps lifecycle.Deps, plan lifecycle.ReconciliationPlan) []lifecycle.Consent {
	t.Helper()
	var approvals []lifecycle.Consent
	for _, phase := range plan.Phases() {
		if phase.ApprovalRequired {
			approvals = append(approvals, plan.Approve(phase.Kind))
		}
	}
	return approvals
}

func writeProjectInstructionPack(t *testing.T, bundle, packID string, surface pack.Surface) {
	t.Helper()
	packDir := filepath.Join(bundle, "packs", packID)
	skill := filepath.Join(packDir, "skills", packID)
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# "+packID+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	instruction := filepath.Join(packDir, "instructions", packID+".md")
	if err := os.MkdirAll(filepath.Dir(instruction), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(instruction, []byte("Shared project guidance from "+packID+".\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(packDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{
  "schema_version": 3,
  "id": %q,
  "version": "1.0.0",
  "description": "Synthetic capability tracer",
  "selectable": true,
  "surfaces": [%q],
  "readiness_obligations": ["runtime-usability", "surface-authorization"],
  "external_requirements": [],
  "origins": [],
  "resources": [{
    "kind": "skill",
    "id": %q,
    "source": %q,
    "description": "Synthetic skill",
    "requires": [],
    "conflicts": [],
    "bindings": [{
      "surface": %q,
      "projection": "skill",
      "name": %q,
      "invocation": %q,
      "mode": "native",
      "sharing": "exclusive",
      "capabilities": [{
        "type": "project-instruction",
        "project_instruction": {"id": %q, "source": %q}
      }]
    }],
    "surface_exclusions": []
  }]
}
`, packID, surface, packID+"-skill", "skills/"+packID, surface, packID+"-skill", packID+"-skill", packID+"-guidance", "instructions/"+packID+".md")
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
}

func projectInstructionAdapter(t *testing.T, bundle string, surface pack.Surface) lifecycle.SurfaceAdapter {
	t.Helper()
	switch surface {
	case pack.SurfaceAgents:
		return agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), "")
	default:
		t.Fatalf("unsupported test surface %s", surface)
		return nil
	}
}

func uninstallProjectInstructionPack(t *testing.T, project, packyHome, packID string, surface pack.Surface, adapter lifecycle.SurfaceAdapter) {
	t.Helper()
	deps := projectUninstallDeps(nil, packyHome, map[pack.Surface]lifecycle.SurfaceAdapter{surface: adapter})
	preview, err := projectinstall.PreviewUninstall(context.Background(), deps, projectinstall.UninstallRequest{PackID: packID, Surface: surface, ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Disposition != lifecycle.ProjectInstallPreviewable {
		t.Fatalf("%s uninstall disposition = %s, blockers = %#v", packID, preview.Disposition, preview.Blockers)
	}
	if _, err := projectinstall.ApplyUninstall(context.Background(), deps, preview, projectinstall.ApproveUninstall(preview)); err != nil {
		t.Fatal(err)
	}
}

func assertProjectInstructionContribution(t *testing.T, project, packID string, want bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(project, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "# Foreign guidance") {
		t.Fatalf("foreign guidance was removed: %q", content)
	}
	id := packID + "-guidance"
	marker := "<!-- packy:project:instruction:" + id + ":start -->"
	if strings.Contains(content, marker) != want {
		t.Fatalf("marker %s presence = %t, want %t: %q", id, strings.Contains(content, marker), want, content)
	}
}
