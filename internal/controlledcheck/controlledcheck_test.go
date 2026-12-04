package controlledcheck_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/controlledcheck"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/platform/toolbin"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

const packID = "slice"

var observedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

// workstation returns the dependencies of controlled checks over a catalog
// that holds fixture, with in-memory Packy Home receipts and evidence and the
// global Agents surface, whose observable host version is *host.
func workstation(t *testing.T, fixture testsupport.Fixture, host *string) controlledcheck.Deps {
	t.Helper()
	bundle := t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := pack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	adapter := lifecycle.WithControlledCheckDescriptor(
		agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), ""),
		func() lifecycle.ControlledCheckDescriptor {
			return lifecycle.ControlledCheckDescriptor{AdapterVersion: "agents-surface/v1", HostVersion: *host, Instructions: []string{"Exercise the Pack."}}
		},
	)
	return controlledcheck.Deps{
		Catalog: catalog, Receipts: receipt.NewMemoryActivationStore(), Evidence: lifecycle.NewMemoryControlledCheckStore(),
		Tools:     toolbin.NewPATHResolver(func(string) (string, error) { return "", errors.New("not found") }),
		Clock:     func() time.Time { return observedAt },
		PackyHome: filepath.Join(t.TempDir(), "packy-home"),
		Adapters:  map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceAgents: adapter},
	}
}

func activate(t *testing.T, deps controlledcheck.Deps) {
	t.Helper()
	ctx := context.Background()
	activation := packactivation.Deps{Catalog: deps.Catalog, Receipts: deps.Receipts, Adapters: deps.Adapters, Clock: deps.Clock}
	plan, err := packactivation.Preview(ctx, activation, lifecycle.ActivationRequest{PackID: packID, Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	required := []lifecycle.ConsentKind{}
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

func record(t *testing.T, deps controlledcheck.Deps, preview lifecycle.ControlledCheckPreview, result readiness.ReadinessValue) readiness.ControlledCheckStatus {
	t.Helper()
	consent, err := controlledcheck.Approve(preview, result)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := controlledcheck.Apply(context.Background(), deps, preview, consent)
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

var global = controlledcheck.Request{PackID: packID, Surface: pack.SurfaceAgents}

func TestApplyRecordsTheConsentedResultOfTheActivePack(t *testing.T) {
	ctx := context.Background()
	host := "agents/1.0.0"
	deps := workstation(t, testsupport.SkillVariants(packID), &host)
	if _, err := controlledcheck.Preview(ctx, deps, global); failurecode.Of(err) != failurecode.NotInstalled {
		t.Fatalf("preview before activation: %v; want %s", err, failurecode.NotInstalled)
	}

	activate(t, deps)

	preview, err := controlledcheck.Preview(ctx, deps, global)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Pack != packID || preview.Scope != lifecycle.ControlledCheckGlobal || preview.HostVersion != host || preview.CurrentEvidence.State != readiness.ControlledCheckUnknown || len(preview.Resources) == 0 {
		t.Fatalf("preview = %+v; want an unknown global check of the active closure", preview)
	}
	recorded := record(t, deps, preview, readiness.ReadinessTrue)
	want := readiness.ControlledCheckStatus{State: readiness.ControlledCheckCurrent, Result: readiness.ReadinessTrue, ObservedAt: "2026-12-01T00:00:00Z", ValidityIdentity: preview.ValidityIdentity}
	if recorded != want {
		t.Fatalf("recorded = %+v; want %+v", recorded, want)
	}
	again, err := controlledcheck.Preview(ctx, deps, global)
	if err != nil {
		t.Fatal(err)
	}
	if again.CurrentEvidence != want {
		t.Fatalf("evidence after recording = %+v; want %+v", again.CurrentEvidence, want)
	}
	if _, err := os.Lstat(deps.PackyHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Packy Home %s exists after recording in memory: %v", deps.PackyHome, err)
	}
}

func TestApplyRejectsAPreviewWhoseHostChanged(t *testing.T) {
	ctx := context.Background()
	host := "agents/1.0.0"
	deps := workstation(t, testsupport.SkillVariants(packID), &host)
	activate(t, deps)
	first, err := controlledcheck.Preview(ctx, deps, global)
	if err != nil {
		t.Fatal(err)
	}
	record(t, deps, first, readiness.ReadinessFalse)

	host = "agents/2.0.0"
	consent, err := controlledcheck.Approve(first, readiness.ReadinessTrue)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controlledcheck.Apply(ctx, deps, first, consent); err == nil {
		t.Fatal("Apply recorded evidence for a preview whose host changed")
	}
	changed, err := controlledcheck.Preview(ctx, deps, global)
	if err != nil {
		t.Fatal(err)
	}
	want := readiness.ControlledCheckStatus{State: readiness.ControlledCheckStale, Result: readiness.ReadinessFalse, ObservedAt: "2026-12-01T00:00:00Z", ValidityIdentity: first.ValidityIdentity}
	if changed.ValidityIdentity == first.ValidityIdentity || changed.CurrentEvidence != want {
		t.Fatalf("preview after the host changed = %s %+v; want a new identity with the earlier result stale (%+v)", changed.ValidityIdentity, changed.CurrentEvidence, want)
	}
}

func TestApplyRequiresConsentToTheExactPreview(t *testing.T) {
	ctx := context.Background()
	host := "agents/1.0.0"
	deps := workstation(t, testsupport.SkillVariants(packID), &host)
	activate(t, deps)
	preview, err := controlledcheck.Preview(ctx, deps, global)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controlledcheck.Approve(preview, readiness.ReadinessUnknown); err == nil {
		t.Fatal("Approve accepted an unknown result")
	}
	if _, err := controlledcheck.Apply(ctx, deps, preview, controlledcheck.Consent{}); err == nil {
		t.Fatal("Apply recorded evidence without consent")
	}
	if again, err := controlledcheck.Preview(ctx, deps, global); err != nil || again.CurrentEvidence.State != readiness.ControlledCheckUnknown {
		t.Fatalf("evidence after refused records = %+v, %v; want unknown", again.CurrentEvidence, err)
	}
}

func TestApplyRecordsTheResultOfTheProjectInstallation(t *testing.T) {
	ctx := context.Background()
	host := "agents/1.0.0"
	deps := workstation(t, testsupport.PortableAllSurfaces(packID), &host)
	root := t.TempDir()
	deps.Contract = projectcontract.NewMemory(root)
	deps.ProjectAdapters = map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceAgents: agents.NewSurfaceAdapter("", "", "", "")}
	project := controlledcheck.Request{PackID: packID, Surface: pack.SurfaceAgents, ProjectRoot: root}
	if _, err := controlledcheck.Preview(ctx, deps, project); failurecode.Of(err) != failurecode.NotInstalled {
		t.Fatalf("preview before installation: %v; want %s", err, failurecode.NotInstalled)
	}
	install := projectinstall.Deps{Catalog: deps.Catalog, Contract: deps.Contract, Clock: deps.Clock, PackyHome: deps.PackyHome, Adapters: deps.Adapters}
	plan, err := projectinstall.Preview(ctx, install, projectinstall.InstallRequest{PackID: packID, Surface: pack.SurfaceAgents, ProjectRoot: root, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectinstall.Apply(ctx, install, plan, projectinstall.Approve(plan, false)); err != nil {
		t.Fatal(err)
	}

	preview, err := controlledcheck.Preview(ctx, deps, project)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Scope != lifecycle.ControlledCheckProject || preview.ProjectDigest == "" || preview.CurrentEvidence.State != readiness.ControlledCheckUnknown {
		t.Fatalf("project preview = %+v; want an unknown project check", preview)
	}
	recorded := record(t, deps, preview, readiness.ReadinessTrue)
	if recorded.State != readiness.ControlledCheckCurrent || recorded.Result != readiness.ReadinessTrue || recorded.ValidityIdentity != preview.ValidityIdentity {
		t.Fatalf("project record = %+v; want current positive evidence for %s", recorded, preview.ValidityIdentity)
	}
	if global, err := controlledcheck.Preview(ctx, deps, global); failurecode.Of(err) != failurecode.NotInstalled {
		t.Fatalf("global preview of a project-only Pack = %+v, %v; want %s", global, err, failurecode.NotInstalled)
	}
}
