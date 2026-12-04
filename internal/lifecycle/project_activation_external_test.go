package lifecycle_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

type projectInstallFixture struct {
	deps           lifecycle.Deps
	catalog        pack.Catalog
	adapter        lifecycle.SurfaceAdapter
	project        string
	packyHome      string
	packID         string
	resource       pack.ResourceIdentity
	currentVersion string
	candidate      testsupport.Fixture
}

func newProjectInstallFixture(t *testing.T) projectInstallFixture {
	t.Helper()
	fixture := testsupport.CapabilityRich("project-runtime")
	bundle := t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	resourceIdentity := fixture.OperationalResource()
	resource := pack.ResourceIdentity{Kind: resourceIdentity.Kind, ID: resourceIdentity.ID}
	project := t.TempDir()
	adapter := agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "global-skills"), filepath.Join(t.TempDir(), "roles"), "")
	return projectInstallFixture{
		deps: lifecycle.Deps{Catalog: catalog}, catalog: catalog, adapter: adapter, project: project,
		packyHome: filepath.Join(t.TempDir(), ".packy"),
		packID:    fixture.ID(), resource: resource,
		currentVersion: fixture.CurrentVersion(), candidate: fixture.Candidate(),
	}
}

func TestProjectUpdateFreshnessReplaysTheExactSurfaceUpdate(t *testing.T) {
	fixture := newProjectInstallFixture(t)
	install, err := lifecycle.PreviewProjectInstall(context.Background(), fixture.deps, lifecycle.ProjectInstallRequest{
		PackID: fixture.packID, Surface: pack.SurfaceAgents, ProjectRoot: fixture.project, PackyHome: fixture.packyHome,
		Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{fixture.resource}},
	}, fixture.adapter)
	if err != nil {
		t.Fatal(err)
	}
	if install.Pack.Version != fixture.currentVersion {
		t.Fatalf("installed fixture version = %q, want current %q", install.Pack.Version, fixture.currentVersion)
	}
	if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(fixture.catalog, nil, fixture.packyHome, fixture.adapter), install, projectinstall.Approve(install, false)); err != nil {
		t.Fatal(err)
	}
	updatedBundle := t.TempDir()
	if err := fixture.candidate.WriteCatalog(updatedBundle); err != nil {
		t.Fatal(err)
	}
	updatedCatalog, err := pack.DiscoverForDurableIntents(context.Background(), updatedBundle)
	if err != nil {
		t.Fatal(err)
	}
	updatedAdapter := agents.NewSurfaceAdapter(updatedBundle, filepath.Join(t.TempDir(), "global-skills"), filepath.Join(t.TempDir(), "roles"), "")
	updatedDeps := lifecycle.Deps{Catalog: updatedCatalog}
	preview, err := lifecycle.PreviewProjectUpdate(context.Background(), updatedDeps, lifecycle.ProjectUpdateRequest{PackID: fixture.packID, Surface: pack.SurfaceAgents, ProjectRoot: fixture.project, PackyHome: fixture.packyHome}, updatedAdapter)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Pack.Version != fixture.candidate.CurrentVersion() {
		t.Fatalf("updated fixture version = %q, want candidate %q", preview.Pack.Version, fixture.candidate.CurrentVersion())
	}
	fresh, err := lifecycle.RepreviewProjectInstall(context.Background(), updatedDeps, preview, updatedAdapter)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Observation != preview.Observation || fresh.Disposition != lifecycle.ProjectInstallPreviewable || len(fresh.Blockers) != 0 {
		t.Fatalf("unchanged surface update repreview = %s %#v; want the sealed preview", fresh.Disposition, fresh.Blockers)
	}
}

func TestProjectActivationRequiresAProjectInstallation(t *testing.T) {
	fixture := newProjectInstallFixture(t)
	_, err := lifecycle.PreviewProjectActivation(context.Background(), lifecycle.Deps{}, lifecycle.ProjectActivationRequest{PackID: fixture.packID, Surface: pack.SurfaceAgents, ProjectRoot: fixture.project, PackyHome: fixture.packyHome, Adapter: fixture.adapter})
	if err == nil || !strings.Contains(err.Error(), "project installation") {
		t.Fatalf("missing installation error = %v", err)
	}
}

func TestProjectActivationIsNotRequiredForDeclarativeOnlyInstallation(t *testing.T) {
	fixture := newProjectInstallFixture(t)
	install, err := lifecycle.PreviewProjectInstall(context.Background(), fixture.deps, lifecycle.ProjectInstallRequest{
		PackID: fixture.packID, Surface: pack.SurfaceAgents, ProjectRoot: fixture.project, PackyHome: fixture.packyHome,
		Selection: pack.ResourceSelection{Mode: pack.SelectionCustom, Roots: []pack.ResourceIdentity{fixture.resource}},
	}, fixture.adapter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectinstall.Apply(context.Background(), projectInstallDeps(fixture.catalog, nil, fixture.packyHome, fixture.adapter), install, projectinstall.Approve(install, false)); err != nil {
		t.Fatalf("apply synthetic project install: %v; preview=%+v", err, install)
	}
	preview, err := lifecycle.PreviewProjectActivation(context.Background(), fixture.deps, lifecycle.ProjectActivationRequest{PackID: fixture.packID, Surface: pack.SurfaceAgents, ProjectRoot: fixture.project, PackyHome: fixture.packyHome, Adapter: fixture.adapter})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Disposition != lifecycle.ProjectActivationNotRequired || preview.RuntimeRequired || len(preview.Categories) != 0 {
		t.Fatalf("declarative preview = %+v", preview)
	}
	status, err := lifecycle.InspectProjectStatus(context.Background(), lifecycle.ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, ProjectRoot: fixture.project, PackID: fixture.packID, Surface: pack.SurfaceAgents, PackyHome: fixture.packyHome, RequireUsable: true, Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceAgents: fixture.adapter}})
	if err != nil || len(status.Packs) != 1 || status.Packs[0].Runtime != lifecycle.ProjectRuntimeNotRequired || status.Packs[0].RequirementSatisfied || status.Packs[0].Readiness.Configured != readiness.ReadinessTrue || status.Packs[0].Readiness.Authorized != readiness.ReadinessUnknown || status.Packs[0].Readiness.Usable != readiness.ReadinessUnknown {
		t.Fatalf("declarative status = %+v, %v", status, err)
	}
	if _, err := lifecycle.ApplyProjectActivation(context.Background(), fixture.deps, lifecycle.ProjectActivationApplyRequest{Plan: preview, Adapter: fixture.adapter}); err == nil || !strings.Contains(err.Error(), "not-required") {
		t.Fatalf("empty activation error = %v", err)
	}
}
