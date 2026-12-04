package capabilitypack_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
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
			adapters := offlineProjectUninstallAdapters()

			preview, err := capabilitypack.PreviewProjectUninstall(context.Background(), capabilitypack.ProjectUninstallRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, PackID: sharedSurfacePack, ProjectRoot: project}, adapters)
			if err != nil {
				t.Fatal(err)
			}
			if preview.Scope != capabilitypack.ProjectUninstallPack || preview.Disposition != capabilitypack.ProjectInstallPreviewable {
				t.Fatalf("complete uninstall preview scope=%s disposition=%s blockers=%#v", preview.Scope, preview.Disposition, preview.Blockers)
			}
			want := map[capabilitypack.Surface]string{capabilitypack.SurfaceAgents: ".agents/skills/guide", capabilitypack.SurfaceClaude: ".claude/skills/guide"}
			got := map[capabilitypack.Surface]string{}
			for _, projection := range preview.Projections {
				if projection.Resource.String() == "skill:guide" {
					got[projection.Surface] = filepath.ToSlash(projection.Target)
				}
			}
			if len(got) != len(want) || got[capabilitypack.SurfaceAgents] != want[capabilitypack.SurfaceAgents] || got[capabilitypack.SurfaceClaude] != want[capabilitypack.SurfaceClaude] {
				t.Fatalf("complete uninstall projections = %#v, want skill:guide on %#v", preview.Projections, want)
			}

			if _, err := capabilitypack.ApplyProjectUninstall(context.Background(), capabilitypack.ProjectUninstallApplyRequest{Preview: preview, PackyHome: packyHome, Adapters: adapters}); err != nil {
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
			installation, err := capabilitypack.LoadProjectInstallation(projectcontract.Files{}, project)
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
			if report := capabilitypack.VerifyProject(context.Background(), projectcontract.Files{}, project, adapters, testObservedAt); report.Result == capabilitypack.ProjectVerificationFailed {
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
			preview, err := capabilitypack.PreviewProjectUninstall(context.Background(), capabilitypack.ProjectUninstallRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, PackID: sharedSurfacePack, ProjectRoot: project}, offlineProjectUninstallAdapters())
			if err != nil {
				t.Fatal(err)
			}
			if preview.Disposition != capabilitypack.ProjectInstallBlocked {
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
		surface capabilitypack.Surface
	}
	installs := []install{{sharedSurfacePack, capabilitypack.SurfaceAgents}, {sharedSurfacePack, capabilitypack.SurfaceClaude}}
	for _, fixture := range append([]testsupport.Fixture{testsupport.SkillVariants(sharedSurfacePack)}, others...) {
		if err := fixture.WriteCatalog(bundle); err != nil {
			t.Fatal(err)
		}
		if fixture.ID() != sharedSurfacePack {
			installs = append(installs, install{fixture.ID(), capabilitypack.SurfaceAgents})
		}
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	facade := capabilitypack.NewFacade(catalog)
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	adapters := map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), ""),
		capabilitypack.SurfaceClaude: claudecode.NewSurfaceAdapter(bundle, claudecode.NewCanonicalLayout(""), "", "", nil, nil),
	}
	for _, step := range installs {
		adapter := adapters[step.surface]
		preview, err := facade.PreviewProjectInstall(context.Background(), capabilitypack.ProjectInstallRequest{PackID: step.pack, Surface: step.surface, ProjectRoot: project, PackyHome: packyHome}, adapter)
		if err != nil || preview.Disposition != capabilitypack.ProjectInstallPreviewable {
			t.Fatalf("install %s on %s = %s blockers=%#v err=%v", step.pack, step.surface, preview.Disposition, preview.Blockers, err)
		}
		if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(catalog, nil, packyHome, adapter), preview, projectinstall.Approve(preview, false)); err != nil {
			t.Fatalf("install %s on %s: %v", step.pack, step.surface, err)
		}
	}
	return project, packyHome
}

func offlineProjectUninstallAdapters() map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter("", "", "", ""),
		capabilitypack.SurfaceClaude: claudecode.NewSurfaceAdapter("", claudecode.NewCanonicalLayout(""), "", "", nil, nil),
	}
}
