package lifecycle_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/surface/agents"
	"github.com/yersonargotev/packy/internal/surface/claude"
)

const sharedSurfacePack = "shared-surfaces"

func TestCompleteProjectUninstallRemovesASharedResourceFromEverySurface(t *testing.T) {
	for _, name := range []string{"only-pack", "with-another-pack"} {
		t.Run(name, func(t *testing.T) {
			var others []testsupport.Fixture
			if name == "with-another-pack" {
				others = append(others, testsupport.PortableAllSurfaces("other-pack"))
			}
			project, packyHome := installSharedSurfaceProject(t, others...)
			deps := projectUninstallDeps(nil, packyHome, offlineProjectUninstallAdapters())

			preview, err := projectinstall.PreviewUninstall(context.Background(), deps, projectinstall.UninstallRequest{PackID: sharedSurfacePack, ProjectRoot: project})
			if err != nil {
				t.Fatal(err)
			}
			if preview.Scope != lifecycle.ProjectUninstallPack || preview.Disposition != lifecycle.ProjectInstallPreviewable {
				t.Fatalf("complete uninstall preview scope=%s disposition=%s blockers=%#v", preview.Scope, preview.Disposition, preview.Blockers)
			}
			want := map[pack.Surface]string{pack.SurfaceAgents: ".agents/skills/guide", pack.SurfaceClaude: ".claude/skills/guide"}
			got := map[pack.Surface]string{}
			for _, projection := range preview.Projections {
				if projection.Resource.String() == "skill:guide" {
					got[projection.Surface] = filepath.ToSlash(projection.Target)
				}
			}
			if len(got) != len(want) || got[pack.SurfaceAgents] != want[pack.SurfaceAgents] || got[pack.SurfaceClaude] != want[pack.SurfaceClaude] {
				t.Fatalf("complete uninstall projections = %#v, want skill:guide on %#v", preview.Projections, want)
			}

			if _, err := projectinstall.ApplyUninstall(context.Background(), deps, preview, projectinstall.ApproveUninstall(preview)); err != nil {
				t.Fatal(err)
			}
			for _, target := range want {
				if _, err := os.Lstat(filepath.Join(project, target)); !os.IsNotExist(err) {
					t.Fatalf("complete uninstall retained %s: %v", target, err)
				}
			}
			if len(others) == 0 {
				for _, contract := range []string{"packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
					if _, err := os.Lstat(filepath.Join(project, contract)); !os.IsNotExist(err) {
						t.Fatalf("complete uninstall of the only Pack retained %s: %v", contract, err)
					}
				}
				return
			}
			installation, err := lifecycle.LoadProjectInstallation(projectcontract.Files{}, project)
			if err != nil {
				t.Fatal(err)
			}
			if len(installation.Manifest.Packs) != 1 || installation.Manifest.Packs[0].ID != others[0].ID() {
				t.Fatalf("remaining manifest Packs = %#v", installation.Manifest.Packs)
			}
			for _, contract := range []string{"packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
				data, err := os.ReadFile(filepath.Join(project, contract))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), sharedSurfacePack) {
					t.Fatalf("%s still references the uninstalled Pack:\n%s", contract, data)
				}
			}
			if report := lifecycle.VerifyProject(context.Background(), projectcontract.Files{}, project, deps.Adapters, testObservedAt); report.Result == lifecycle.ProjectVerificationFailed {
				t.Fatalf("remaining project does not verify: %#v", report.Findings)
			}
		})
	}
}

func TestCompleteProjectUninstallBlocksOnDriftOnAnySurface(t *testing.T) {
	for _, drifted := range []string{".agents/skills/guide/SKILL.md", ".claude/skills/guide/SKILL.md"} {
		t.Run(drifted, func(t *testing.T) {
			project, _ := installSharedSurfaceProject(t)
			path := filepath.Join(project, drifted)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(data, []byte("local drift\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
			preview, err := lifecycle.PreviewProjectUninstall(context.Background(), lifecycle.ProjectUninstallRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, PackID: sharedSurfacePack, ProjectRoot: project}, offlineProjectUninstallAdapters())
			if err != nil {
				t.Fatal(err)
			}
			if preview.Disposition != lifecycle.ProjectInstallBlocked {
				t.Fatalf("drifted complete uninstall disposition = %s, blockers = %#v", preview.Disposition, preview.Blockers)
			}
			blocked := false
			for _, blocker := range preview.Blockers {
				blocked = blocked || blocker.Code == "project_drift" && filepath.ToSlash(blocker.Target) == filepath.Dir(drifted)
			}
			if !blocked {
				t.Fatalf("drifted complete uninstall blockers = %#v, want project_drift on %s", preview.Blockers, filepath.Dir(drifted))
			}
		})
	}
}

func installSharedSurfaceProject(t *testing.T, others ...testsupport.Fixture) (string, string) {
	t.Helper()
	bundle := t.TempDir()
	type install struct {
		pack    string
		surface pack.Surface
	}
	installs := []install{{sharedSurfacePack, pack.SurfaceAgents}, {sharedSurfacePack, pack.SurfaceClaude}}
	for _, fixture := range append([]testsupport.Fixture{testsupport.SkillVariants(sharedSurfacePack)}, others...) {
		if err := fixture.WriteCatalog(bundle); err != nil {
			t.Fatal(err)
		}
		if fixture.ID() != sharedSurfacePack {
			installs = append(installs, install{fixture.ID(), pack.SurfaceAgents})
		}
	}
	catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	deps := lifecycle.Deps{Catalog: catalog}
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	adapters := map[pack.Surface]lifecycle.SurfaceAdapter{
		pack.SurfaceAgents: agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), ""),
		pack.SurfaceClaude: claude.NewSurfaceAdapter(bundle, claude.NewCanonicalLayout(""), "", "", nil, nil),
	}
	for _, step := range installs {
		adapter := adapters[step.surface]
		preview, err := lifecycle.PreviewProjectInstall(context.Background(), deps, lifecycle.ProjectInstallRequest{PackID: step.pack, Surface: step.surface, ProjectRoot: project, PackyHome: packyHome}, adapter)
		if err != nil || preview.Disposition != lifecycle.ProjectInstallPreviewable {
			t.Fatalf("install %s on %s = %s blockers=%#v err=%v", step.pack, step.surface, preview.Disposition, preview.Blockers, err)
		}
		if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(catalog, nil, packyHome, adapter), preview, projectinstall.Approve(preview, false)); err != nil {
			t.Fatalf("install %s on %s: %v", step.pack, step.surface, err)
		}
	}
	return project, packyHome
}

func offlineProjectUninstallAdapters() map[pack.Surface]lifecycle.SurfaceAdapter {
	return map[pack.Surface]lifecycle.SurfaceAdapter{
		pack.SurfaceAgents: agents.NewSurfaceAdapter("", "", "", ""),
		pack.SurfaceClaude: claude.NewSurfaceAdapter("", claude.NewCanonicalLayout(""), "", "", nil, nil),
	}
}
