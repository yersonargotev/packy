package capabilitypack_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
)

// contractGuardAdapter fails the test when a surface adapter receives an
// action on a Project Pack contract file.
type contractGuardAdapter struct {
	capabilitypack.SurfaceAdapter
	t       *testing.T
	project string
	batches *int
}

func (a contractGuardAdapter) ApplyProjections(ctx context.Context, actions []capabilitypack.ProjectionAction) *capabilitypack.ProjectionActionError {
	for _, action := range actions {
		if name, ok := projectcontract.NameOf(a.project, action.Target); ok {
			a.t.Errorf("surface adapter received %s for contract file %s", action.ID, name)
		}
	}
	*a.batches++
	return a.SurfaceAdapter.ApplyProjections(ctx, actions)
}

func TestProjectLifecycleWritesTheContractOnlyThroughItsStore(t *testing.T) {
	ctx := context.Background()
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	contract := projectcontract.NewMemory(project)
	catalog, adapter := journalCatalog(t, testsupport.SkillVariants(journalAlpha, testsupport.SurfaceAgents))
	batches := 0
	guarded := contractGuardAdapter{SurfaceAdapter: adapter, t: t, project: project, batches: &batches}

	deps := projectInstallDeps(catalog, contract, packyHome, guarded)
	preview, err := projectinstall.Preview(ctx, deps, projectinstall.InstallRequest{PackID: journalAlpha, Surface: capabilitypack.SurfaceAgents, ProjectRoot: project})
	if err != nil || preview.Disposition != capabilitypack.ProjectInstallPreviewable {
		t.Fatalf("install preview = %s, %v", preview.Disposition, err)
	}
	if _, err := projectinstall.Apply(ctx, deps, preview, projectinstall.Approve(preview, false)); err != nil {
		t.Fatal(err)
	}
	if batches == 0 {
		t.Fatal("install wrote no projection through the surface adapter")
	}
	for _, name := range []projectcontract.Name{projectcontract.Manifest, projectcontract.Lock, projectcontract.Notices} {
		if file, err := contract.Stat(project, name); err != nil || !file.Regular || file.Mode != 0o644 {
			t.Fatalf("installed %s in the contract store = %#v, %v", name, file, err)
		}
		if content, err := contract.Read(project, name); err != nil || len(content) == 0 {
			t.Fatalf("installed %s content in the contract store = %q, %v", name, content, err)
		}
		if _, err := os.Lstat(filepath.Join(project, string(name))); !os.IsNotExist(err) {
			t.Fatalf("install wrote %s to disk instead of the contract store: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(project, ".agents", "skills", "guide", "SKILL.md")); err != nil {
		t.Fatalf("installed projection: %v", err)
	}
	status, err := capabilitypack.InspectProjectStatus(ctx, capabilitypack.ProjectStatusRequest{ObservedAt: testObservedAt, ProjectRoot: project, Contract: contract, Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: adapter}})
	if err != nil || len(status.Packs) != 1 || status.Packs[0].Installation != capabilitypack.ProjectInstallationInstalled {
		t.Fatalf("status from the contract store = %#v, %v", status.Packs, err)
	}

	adapters := offlineProjectUninstallAdapters()
	for surface, offline := range adapters {
		adapters[surface] = contractGuardAdapter{SurfaceAdapter: offline, t: t, project: project, batches: &batches}
	}
	uninstall, err := capabilitypack.PreviewProjectUninstall(ctx, capabilitypack.ProjectUninstallRequest{ObservedAt: testObservedAt, PackID: journalAlpha, ProjectRoot: project, Contract: contract}, adapters)
	if err != nil || uninstall.Disposition != capabilitypack.ProjectInstallPreviewable {
		t.Fatalf("uninstall preview = %s %#v, %v", uninstall.Disposition, uninstall.Blockers, err)
	}
	if _, err := capabilitypack.ApplyProjectUninstall(ctx, capabilitypack.ProjectUninstallApplyRequest{Preview: uninstall, PackyHome: packyHome, Adapters: adapters}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []projectcontract.Name{projectcontract.Manifest, projectcontract.Lock, projectcontract.Notices} {
		if file, err := contract.Stat(project, name); err != nil || file.Exists {
			t.Fatalf("uninstalled %s in the contract store = %#v, %v", name, file, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(project, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the projection: %v", err)
	}
}

func TestProjectInstallOverADanglingNoticesLinkChangesNothing(t *testing.T) {
	ctx := context.Background()
	bundle := t.TempDir()
	writeProjectInstructionPack(t, bundle, "synthetic-alpha", capabilitypack.SurfaceAgents)
	catalog, err := capabilitypack.DiscoverForDurableIntents(ctx, bundle)
	if err != nil {
		t.Fatal(err)
	}
	facade := capabilitypack.NewFacade(catalog)
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	if err := os.Symlink("missing-target", filepath.Join(project, "PACKY-NOTICES.md")); err != nil {
		t.Fatal(err)
	}
	adapter := projectInstructionAdapter(t, bundle, capabilitypack.SurfaceAgents)
	preview, err := facade.PreviewProjectInstall(ctx, capabilitypack.ProjectInstallRequest{PackID: "synthetic-alpha", Surface: capabilitypack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome}, adapter)
	if err != nil || preview.Disposition != capabilitypack.ProjectInstallPreviewable {
		t.Fatalf("install preview = %s %#v, %v", preview.Disposition, preview.Blockers, err)
	}
	_, err = projectinstall.Apply(ctx, projectInstallDeps(catalog, nil, packyHome, adapter), preview, projectinstall.Approve(preview, false))
	var mutation capabilitypack.ProjectMutationError
	if want := "apply projection project-contract:notices: target changed after preflight: expected missing, observed broken"; !errors.As(err, &mutation) || mutation.Error() != want || !mutation.RollbackVerified {
		t.Fatalf("install over a dangling notices link = %v; want %q", err, want)
	}
	entries, err := os.ReadDir(project)
	if err != nil || len(entries) != 1 || entries[0].Name() != "PACKY-NOTICES.md" || entries[0].Type() != os.ModeSymlink {
		t.Fatalf("project after the refused install = %v, %v; want only the notices link", entries, err)
	}
}
