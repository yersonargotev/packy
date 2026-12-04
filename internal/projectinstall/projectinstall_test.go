package projectinstall_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

const packID = "slice"

var observedAt = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

type project struct {
	root     string
	contract *projectcontract.Memory
	deps     projectinstall.Deps
}

func newProject(t *testing.T, fixture testsupport.Fixture) project {
	t.Helper()
	root := t.TempDir()
	contract := projectcontract.NewMemory(root)
	p := project{root: root, contract: contract}
	p.deps = p.depsFor(t, fixture)
	return p
}

func (p project) depsFor(t *testing.T, fixture testsupport.Fixture) projectinstall.Deps {
	t.Helper()
	bundle := t.TempDir()
	if err := fixture.WriteCatalog(bundle); err != nil {
		t.Fatal(err)
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	adapter := agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), "")
	packyHome := filepath.Join(filepath.Dir(p.root), ".packy")
	if p.deps.PackyHome != "" {
		packyHome = p.deps.PackyHome
	}
	return projectinstall.Deps{
		Catalog: catalog, Contract: p.contract, Clock: func() time.Time { return observedAt }, PackyHome: packyHome,
		Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: adapter},
	}
}

func (p project) preview(t *testing.T, selection capabilitypack.ResourceSelection) capabilitypack.ProjectInstallPlan {
	t.Helper()
	plan, err := projectinstall.Preview(context.Background(), p.deps, projectinstall.InstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root, Selection: selection})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func (p project) contractFile(t *testing.T, name projectcontract.Name) string {
	t.Helper()
	content, err := p.contract.Read(p.root, name)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func roots(values ...string) capabilitypack.ResourceSelection {
	selection := capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionCustom}
	for _, value := range values {
		resource, err := capabilitypack.ParseResourceIdentity(value)
		if err != nil {
			panic(err)
		}
		selection.Roots = append(selection.Roots, resource)
	}
	return selection
}

func TestInstallAppliesTheApprovedPlanAndThenConverges(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	plan := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	if plan.Disposition != capabilitypack.ProjectInstallPreviewable || p.contractFile(t, projectcontract.Manifest) != "" {
		t.Fatalf("preview = %s with manifest %q; want previewable and nothing written", plan.Disposition, p.contractFile(t, projectcontract.Manifest))
	}
	result, err := projectinstall.Apply(context.Background(), p.deps, plan, projectinstall.Approve(plan, false))
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != projectinstall.Verified || result.Projections != 1 || result.Observation == "" {
		t.Fatalf("apply = %+v; want one verified projection", result)
	}
	if manifest := p.contractFile(t, projectcontract.Manifest); !strings.Contains(manifest, `"id": "slice"`) {
		t.Fatalf("manifest = %q; want the installed Pack", manifest)
	}
	if lock, notices := p.contractFile(t, projectcontract.Lock), p.contractFile(t, projectcontract.Notices); lock == "" || notices == "" {
		t.Fatalf("lock %q and notices %q; want both written", lock, notices)
	}
	if _, err := os.Stat(filepath.Join(p.root, "packy.json")); !os.IsNotExist(err) {
		t.Fatalf("install wrote the manifest to disk: %v", err)
	}

	again := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	if again.Disposition != capabilitypack.ProjectInstallConverged {
		t.Fatalf("preview after install = %s; want converged", again.Disposition)
	}
	lock := p.contractFile(t, projectcontract.Lock)
	result, err = projectinstall.Apply(context.Background(), p.deps, again, projectinstall.Approve(again, false))
	if err != nil || result.Status != projectinstall.NoOp || p.contractFile(t, projectcontract.Lock) != lock {
		t.Fatalf("apply of a converged plan = %+v, %v; want a no-op that keeps the lock", result, err)
	}
}

func TestApplyRefusesAPlanTheProjectNoLongerMatches(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	plan := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	foreign := filepath.Join(p.root, ".agents", "skills", "guide", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("foreign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := projectinstall.Apply(context.Background(), p.deps, plan, projectinstall.Approve(plan, false))
	var stale capabilitypack.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("apply after the project changed = %v; want a stale plan", err)
	}
	if got, _ := os.ReadFile(foreign); string(got) != "foreign\n" || p.contractFile(t, projectcontract.Manifest) != "" {
		t.Fatalf("refused apply changed the project: %q, manifest %q", got, p.contractFile(t, projectcontract.Manifest))
	}
}

func TestApplyRequiresConsentToTheExactPlan(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	plan := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	other := plan
	other.Observation = "another preview"
	if _, err := projectinstall.Apply(context.Background(), p.deps, plan, projectinstall.Approve(other, false)); err == nil {
		t.Fatal("apply accepted consent to another preview")
	}
	if p.contractFile(t, projectcontract.Manifest) != "" {
		t.Fatal("apply without consent wrote the manifest")
	}
}

func TestUpdateRetirementsRequireDestructiveCleanupConsent(t *testing.T) {
	p := newProject(t, testsupport.CapabilityRich(packID))
	install := p.preview(t, roots("skill:helper", "instruction:guidance"))
	if _, err := projectinstall.Apply(context.Background(), p.deps, install, projectinstall.Approve(install, false)); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(p.root, ".agents", "skills", "helper")
	if _, err := os.Stat(helper); err != nil {
		t.Fatalf("installed helper: %v", err)
	}
	selection := roots("instruction:guidance")
	update, err := projectinstall.PreviewUpdate(context.Background(), p.deps, projectinstall.UpdateRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root, Selection: &selection})
	if err != nil || update.Disposition != capabilitypack.ProjectInstallPreviewable || len(update.Retirements) != 1 {
		t.Fatalf("update preview = %s retirements=%v, %v; want one retirement", update.Disposition, update.Retirements, err)
	}
	if _, err := projectinstall.Apply(context.Background(), p.deps, update, projectinstall.Approve(update, false)); err == nil || !strings.Contains(err.Error(), "destructive-cleanup") {
		t.Fatalf("update without cleanup consent = %v", err)
	}
	if _, err := os.Stat(helper); err != nil {
		t.Fatalf("refused update removed the helper: %v", err)
	}
	result, err := projectinstall.Apply(context.Background(), p.deps, update, projectinstall.Approve(update, true))
	if err != nil || result.Status != projectinstall.Verified {
		t.Fatalf("update with cleanup consent = %+v, %v", result, err)
	}
	if _, err := os.Stat(helper); !os.IsNotExist(err) {
		t.Fatalf("retired helper remains: %v", err)
	}
	if lock := p.contractFile(t, projectcontract.Lock); strings.Contains(lock, `"id": "helper"`) {
		t.Fatalf("lock still records the retired helper:\n%s", lock)
	}
}

func TestUpdateMovesTheProjectToTheCurrentCatalogVersion(t *testing.T) {
	fixture := testsupport.SkillVariants(packID, testsupport.SurfaceAgents)
	p := newProject(t, fixture)
	install := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	if _, err := projectinstall.Apply(context.Background(), p.deps, install, projectinstall.Approve(install, false)); err != nil {
		t.Fatal(err)
	}
	candidate := fixture.Candidate()
	p.deps = p.depsFor(t, candidate)
	update, err := projectinstall.PreviewUpdate(context.Background(), p.deps, projectinstall.UpdateRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root})
	if err != nil || update.Disposition != capabilitypack.ProjectInstallPreviewable || update.Pack.Version != candidate.CurrentVersion() {
		t.Fatalf("update preview = %s at %s, %v; want previewable at %s", update.Disposition, update.Pack.Version, err, candidate.CurrentVersion())
	}
	result, err := projectinstall.Apply(context.Background(), p.deps, update, projectinstall.Approve(update, false))
	if err != nil || result.Status != projectinstall.Verified {
		t.Fatalf("update = %+v, %v", result, err)
	}
	if manifest := p.contractFile(t, projectcontract.Manifest); !strings.Contains(manifest, `"version": "`+candidate.CurrentVersion()+`"`) {
		t.Fatalf("manifest after update = %s; want version %s", manifest, candidate.CurrentVersion())
	}
}

func (p project) install(t *testing.T) {
	t.Helper()
	plan := p.preview(t, capabilitypack.ResourceSelection{Mode: capabilitypack.SelectionAll})
	if _, err := projectinstall.Apply(context.Background(), p.deps, plan, projectinstall.Approve(plan, false)); err != nil {
		t.Fatal(err)
	}
}

func (p project) previewUninstall(t *testing.T, force bool) capabilitypack.ProjectUninstallPlan {
	t.Helper()
	plan, err := projectinstall.PreviewUninstall(context.Background(), p.deps, projectinstall.UninstallRequest{PackID: packID, ProjectRoot: p.root, Force: force})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestUninstallRemovesThePackAndThenConverges(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	plan := p.previewUninstall(t, false)
	if plan.Disposition != capabilitypack.ProjectInstallPreviewable || plan.Scope != capabilitypack.ProjectUninstallPack || p.contractFile(t, projectcontract.Lock) == "" {
		t.Fatalf("preview = %s scope %s; want a previewable complete uninstall that writes nothing", plan.Disposition, plan.Scope)
	}
	result, err := projectinstall.ApplyUninstall(context.Background(), p.deps, plan, projectinstall.ApproveUninstall(plan))
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != projectinstall.Verified || result.Projections != 1 || result.Observation != plan.Observation {
		t.Fatalf("apply = %+v; want one verified removal of the approved plan", result)
	}
	for _, name := range []projectcontract.Name{projectcontract.Manifest, projectcontract.Lock, projectcontract.Notices} {
		if content := p.contractFile(t, name); content != "" {
			t.Fatalf("uninstall kept %s:\n%s", name, content)
		}
	}
	if _, err := os.Stat(filepath.Join(p.root, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the projection or its empty parents: %v", err)
	}
	if again := p.previewUninstall(t, false); again.Disposition != capabilitypack.ProjectInstallConverged {
		t.Fatalf("preview after uninstall = %s; want converged", again.Disposition)
	}
}

func TestUninstallRequiresConsentToTheExactPlan(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	plan := p.previewUninstall(t, false)
	other := plan
	other.Observation = "another preview"
	lock := p.contractFile(t, projectcontract.Lock)
	if _, err := projectinstall.ApplyUninstall(context.Background(), p.deps, plan, projectinstall.ApproveUninstall(other)); err == nil {
		t.Fatal("uninstall accepted consent to another preview")
	}
	if p.contractFile(t, projectcontract.Lock) != lock {
		t.Fatal("uninstall without consent changed the lock")
	}
}

func TestUninstallRefusesAPlanTheProjectNoLongerMatches(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	plan := p.previewUninstall(t, false)
	skill := filepath.Join(p.root, ".agents", "skills", "guide", "SKILL.md")
	if err := os.WriteFile(skill, []byte("operator edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := p.contractFile(t, projectcontract.Lock)
	_, err := projectinstall.ApplyUninstall(context.Background(), p.deps, plan, projectinstall.ApproveUninstall(plan))
	var stale capabilitypack.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("uninstall after the project changed = %v; want a stale plan", err)
	}
	if got, _ := os.ReadFile(skill); string(got) != "operator edit\n" || p.contractFile(t, projectcontract.Lock) != lock {
		t.Fatalf("refused uninstall changed the project: %q", got)
	}
}

func TestUninstallRemovesDriftOnlyWithForce(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	skill := filepath.Join(p.root, ".agents", "skills", "guide", "SKILL.md")
	if err := os.WriteFile(skill, []byte("operator edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocked := p.previewUninstall(t, false)
	_, err := projectinstall.ApplyUninstall(context.Background(), p.deps, blocked, projectinstall.ApproveUninstall(blocked))
	var notActionable capabilitypack.ProjectUninstallNotActionableError
	if blocked.Disposition != capabilitypack.ProjectInstallBlocked || !errors.As(err, &notActionable) {
		t.Fatalf("drifted uninstall = %s, %v; want a blocked plan that Apply refuses", blocked.Disposition, err)
	}
	if got, _ := os.ReadFile(skill); string(got) != "operator edit\n" {
		t.Fatalf("refused uninstall changed the drifted projection: %q", got)
	}
	forced := p.previewUninstall(t, true)
	if forced.Disposition != capabilitypack.ProjectInstallPreviewable || len(forced.ForcedRemovals) != 1 {
		t.Fatalf("forced preview = %s with %d forced removals; want one", forced.Disposition, len(forced.ForcedRemovals))
	}
	if _, err := projectinstall.ApplyUninstall(context.Background(), p.deps, forced, projectinstall.ApproveUninstall(forced)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skill); !os.IsNotExist(err) || p.contractFile(t, projectcontract.Lock) != "" {
		t.Fatalf("forced uninstall kept the drifted projection or the lock: %v", err)
	}
}

func TestSurfaceUninstallRemovesTheSurfaceAndItsPersonalActivation(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	request := projectinstall.UninstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root}
	plan, err := projectinstall.PreviewSurfaceUninstall(context.Background(), p.deps, request)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Disposition != capabilitypack.ProjectInstallPreviewable || plan.Pack.ID != packID || plan.Deactivation.Disposition != capabilitypack.ProjectDeactivationConverged || len(plan.Effects) == 0 {
		t.Fatalf("preview = %s pack %q deactivation %s effects %d; want a previewable uninstall with no personal activation", plan.Disposition, plan.Pack.ID, plan.Deactivation.Disposition, len(plan.Effects))
	}
	other := plan
	other.Uninstall.Observation = "another preview"
	lock := p.contractFile(t, projectcontract.Lock)
	if _, err := projectinstall.ApplySurfaceUninstall(context.Background(), p.deps, plan, projectinstall.ApproveSurfaceUninstall(other)); err == nil || p.contractFile(t, projectcontract.Lock) != lock {
		t.Fatalf("surface uninstall with consent to another preview = %v; want a refusal that writes nothing", err)
	}
	result, err := projectinstall.ApplySurfaceUninstall(context.Background(), p.deps, plan, projectinstall.ApproveSurfaceUninstall(plan))
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != projectinstall.Verified || result.Observation != plan.Uninstall.Observation || p.contractFile(t, projectcontract.Lock) != "" {
		t.Fatalf("apply = %+v; want the verified removal of the approved plan", result)
	}
}

func TestSurfaceUninstallRefusesAnUndeclaredPackAndABlockedPlan(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	if _, err := projectinstall.PreviewSurfaceUninstall(context.Background(), p.deps, projectinstall.UninstallRequest{PackID: "other", Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root}); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared Pack preview = %v; want a refusal", err)
	}
	if _, err := projectinstall.PreviewSurfaceUninstall(context.Background(), p.deps, projectinstall.UninstallRequest{PackID: packID, ProjectRoot: p.root}); err == nil {
		t.Fatal("surface uninstall preview accepted a request without a surface")
	}
	plan, err := projectinstall.PreviewSurfaceUninstall(context.Background(), p.deps, projectinstall.UninstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: p.root})
	if err != nil {
		t.Fatal(err)
	}
	plan.Disposition = capabilitypack.ProjectInstallBlocked
	lock := p.contractFile(t, projectcontract.Lock)
	_, err = projectinstall.ApplySurfaceUninstall(context.Background(), p.deps, plan, projectinstall.ApproveSurfaceUninstall(plan))
	var blocked capabilitypack.ProjectUninstallNotActionableError
	if !errors.As(err, &blocked) || p.contractFile(t, projectcontract.Lock) != lock {
		t.Fatalf("blocked surface uninstall = %v; want a not-actionable refusal that writes nothing", err)
	}
}

func TestRecoverFindsNoInterruptedApplyAfterAVerifiedInstall(t *testing.T) {
	p := newProject(t, testsupport.SkillVariants(packID, testsupport.SurfaceAgents))
	p.install(t)
	recovery, err := projectinstall.Recover(context.Background(), p.deps, p.root)
	if err != nil || recovery != (capabilitypack.ProjectRecovery{}) {
		t.Fatalf("recover = %+v, %v; want nothing pending", recovery, err)
	}
}
