package packstatus_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/packstatus"
	"github.com/yersonargotev/packy/internal/platform/toolbin"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

const packID = "slice"

var observedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

// workstation returns the dependencies of Pack status over a catalog that
// holds fixture, with in-memory Packy Home receipts and the global Agents
// surface.
func workstation(t *testing.T, fixture testsupport.Fixture) packstatus.Deps {
	t.Helper()
	bundle := t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	return packstatus.Deps{
		Catalog: catalog, Receipts: capabilitypack.NewMemoryActivationStore(), Clock: func() time.Time { return observedAt },
		Tools:    toolbin.NewPATHResolver(func(string) (string, error) { return "", errors.New("not found") }),
		Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), "")},
	}
}

func activate(t *testing.T, deps packstatus.Deps) {
	t.Helper()
	ctx := context.Background()
	activation := packactivation.Deps{Catalog: deps.Catalog, Receipts: deps.Receipts, Adapters: deps.Adapters, Clock: deps.Clock}
	plan, err := packactivation.Preview(ctx, activation, capabilitypack.ActivationRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	required := []capabilitypack.ConsentKind{}
	for _, phase := range plan.Phases() {
		if phase.ApprovalRequired {
			required = append(required, phase.Kind)
		}
	}
	consent, err := packactivation.Approve(plan, required)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := packactivation.Apply(ctx, activation, plan, consent); err != nil {
		t.Fatal(err)
	}
}

func agentsIntent(t *testing.T, deps packstatus.Deps) capabilitypack.ShowIntent {
	t.Helper()
	report, err := packstatus.Show(context.Background(), deps, packID)
	if err != nil {
		t.Fatal(err)
	}
	for _, surface := range report.Surfaces {
		if surface.Surface == capabilitypack.SurfaceAgents {
			return surface.Intent
		}
	}
	t.Fatalf("show reported no Agents surface: %+v", report.Surfaces)
	return capabilitypack.ShowIntent{}
}

func TestStatusAndShowReportTheActivatedPack(t *testing.T) {
	ctx := context.Background()
	deps := workstation(t, testsupport.SkillVariants(packID))
	if intent := agentsIntent(t, deps); intent.Present {
		t.Fatalf("show before activation = %+v; want no Agents intent", intent)
	}
	active, err := packstatus.ActiveStatus(ctx, deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(active.Entries) != 0 {
		t.Fatalf("active status before activation = %+v; want no entry", active.Entries)
	}

	activate(t, deps)

	if intent := agentsIntent(t, deps); !intent.Present || !intent.Active {
		t.Fatalf("show after activation = %+v; want an active Agents intent", intent)
	}
	report, err := packstatus.Status(ctx, deps, capabilitypack.StatusRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Entries) != 1 || report.Entries[0].Pack.ID != packID || !report.Entries[0].Intent.Active || report.Entries[0].LifecycleState != capabilitypack.PackLifecycleActive {
		t.Fatalf("status = %+v; want the active Pack on Agents", report.Entries)
	}
	if report.Entries[0].Projections.Missing != 0 || report.Entries[0].Projections.Verified == 0 {
		t.Fatalf("status projections = %+v; want every projection verified", report.Entries[0].Projections)
	}
	active, err = packstatus.ActiveStatus(ctx, deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(active.Entries) != 1 || active.Entries[0].Pack.ID != packID || active.Entries[0].Surface != capabilitypack.SurfaceAgents {
		t.Fatalf("active status = %+v; want the Pack on Agents", active.Entries)
	}
}

func TestListReturnsTheCatalogCurrentPacks(t *testing.T) {
	fixture := testsupport.PortableAllSurfaces(packID)
	packs, err := packstatus.List(context.Background(), workstation(t, fixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(packs) != 1 || packs[0].ID != packID || packs[0].Version != fixture.CurrentVersion() {
		t.Fatalf("list = %+v; want %s %s", packs, packID, fixture.CurrentVersion())
	}
}

// installed installs fixture on Agents in a project whose Project Pack
// contract is kept in memory, and returns the project status dependencies and
// the project root.
func installed(t *testing.T, fixture testsupport.Fixture) (packstatus.Deps, string) {
	t.Helper()
	ctx := context.Background()
	deps := workstation(t, fixture)
	root := t.TempDir()
	deps.Contract, deps.PackyHome = projectcontract.NewMemory(root), t.TempDir()
	deps.ProjectAdapters = map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter("", "", "", "")}
	install := projectinstall.Deps{Catalog: deps.Catalog, Contract: deps.Contract, Clock: deps.Clock, PackyHome: deps.PackyHome, Adapters: deps.Adapters}
	plan, err := projectinstall.Preview(ctx, install, projectinstall.InstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: root, Selection: capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectinstall.Apply(ctx, install, plan, projectinstall.Approve(plan, false)); err != nil {
		t.Fatal(err)
	}
	return deps, root
}

func removeOneProjection(t *testing.T, root string) {
	t.Helper()
	removed := ""
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || removed != "" || entry.IsDir() {
			return err
		}
		removed = path
		return os.Remove(path)
	})
	if err != nil || removed == "" {
		t.Fatalf("remove a projection under %s: %v (removed %q)", root, err, removed)
	}
}

func TestProjectStatusAndVerifyObserveTheInstalledProject(t *testing.T) {
	ctx := context.Background()
	deps, root := installed(t, testsupport.PortableAllSurfaces(packID))
	status, err := packstatus.ProjectStatus(ctx, deps, packstatus.ProjectRequest{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Packs) != 1 || status.Packs[0].Pack.ID != packID || status.Packs[0].Installation != capabilitypack.ProjectInstallationInstalled {
		t.Fatalf("project status = %+v; want the Pack installed", status.Packs)
	}
	verification := packstatus.Verify(ctx, deps, root)
	if verification.Result != capabilitypack.ProjectVerificationPassed || verification.Summary.Packs != 1 || verification.Summary.Verified != verification.Summary.Projections {
		t.Fatalf("verify = %s %+v; want every projection verified", verification.Result, verification.Summary)
	}

	removeOneProjection(t, root)

	status, err = packstatus.ProjectStatus(ctx, deps, packstatus.ProjectRequest{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Packs) != 1 || status.Packs[0].Installation != capabilitypack.ProjectInstallationDrifted {
		t.Fatalf("project status after drift = %+v; want the Pack drifted", status.Packs)
	}
	if verification := packstatus.Verify(ctx, deps, root); verification.Result != capabilitypack.ProjectVerificationFailed || verification.Summary.Findings == 0 {
		t.Fatalf("verify after drift = %s %+v; want a failed verification with findings", verification.Result, verification.Summary)
	}
}
