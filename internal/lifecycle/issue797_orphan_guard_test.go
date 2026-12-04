package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue797ProjectInstallApplyRejectsOrphanCreatedAfterPreview(t *testing.T) {
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	p := pack.Pack{
		ID: "orphan-race", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude},
		ReadinessObligations: []pack.ReadinessObligation{}, Requires: pack.Requirements{Tools: []string{}}, Resources: []pack.Resource{}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	adapter := &fakeSurfaceAdapter{}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}}
	preview, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{
		PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll},
	}, adapter)
	if err != nil || preview.Disposition != ProjectInstallPreviewable {
		t.Fatalf("initial project install preview = %#v, %v", preview, err)
	}

	rootDigest, err := projectActivationRootDigest(project)
	if err != nil {
		t.Fatal(err)
	}
	resource := pack.ResourceIdentity{Kind: "instruction", ID: "guidance"}
	detail := receipt.ProjectSensitiveDisclosure{Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceClaude, Resource: resource, Detail: "project-trust"}
	state := projectActivationState{
		SchemaVersion: projectActivationDocumentSchemaVersion, PackID: p.ID, Version: p.Version, Surface: pack.SurfaceClaude,
		ProjectRootDigest: rootDigest, SensitiveLockIdentity: "orphan-lock", Active: true,
	}
	if err := saveProjectActivationRecords(packyHome, project, state,
		[]ProjectActivationApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved"}},
		[]projectDisclosureApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved", Details: []receipt.ProjectSensitiveDisclosure{detail}}},
	); err != nil {
		t.Fatal(err)
	}

	fresh, err := RepreviewProjectInstall(context.Background(), deps, preview, adapter)
	if err != nil || fresh.Observation == preview.Observation || fresh.Disposition != ProjectInstallBlocked {
		t.Fatalf("the Preview Apply confirms accepted an orphan created after Preview: %s, %v", fresh.Disposition, err)
	}
	if _, statErr := os.Stat(filepath.Join(project, "packy.json")); !os.IsNotExist(statErr) {
		t.Fatalf("blocked Apply wrote the project manifest: %v", statErr)
	}
}

func TestIssue797FocusedProjectStatusIgnoresUnrelatedOrphan(t *testing.T) {
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	installed := pack.Pack{
		ID: "installed", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}, Requires: pack.Requirements{Tools: []string{}},
		Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
		Contract:  pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	adapter := &syntheticRequirementAdapter{target: filepath.Join(project, ".agents", "skills", "guide")}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{installed}}}
	preview, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{
		PackID: installed.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll},
	}, adapter)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := marshalProjectManifest(preview.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := marshalProjectLock(preview.Lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), lock, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "PACKY-NOTICES.md"), []byte(preview.noticeContent), 0o644); err != nil {
		t.Fatal(err)
	}
	adapter.applied = true

	saveIssue797Orphan(t, packyHome, project, "unrelated", pack.SurfaceClaude)

	report, err := InspectProjectStatus(context.Background(), ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt,
		ProjectRoot: project, PackyHome: packyHome, PackID: installed.ID, Surface: pack.SurfaceAgents,
		Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter},
	})
	if err != nil {
		t.Fatalf("focused status inspected an unrelated orphan: %v", err)
	}
	if len(report.Packs) != 1 || report.Packs[0].Pack.ID != installed.ID || report.Packs[0].Surface != pack.SurfaceAgents {
		t.Fatalf("focused status = %#v", report.Packs)
	}
}

func TestIssue797OrphanFailsProjectStatusRequirements(t *testing.T) {
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	saveIssue797Orphan(t, packyHome, project, "orphan", pack.SurfaceAgents)

	for _, test := range []struct {
		name             string
		requireInstalled bool
		requireUsable    bool
		wantRequirement  string
	}{
		{name: "installed", requireInstalled: true, wantRequirement: "installed"},
		{name: "usable", requireUsable: true, wantRequirement: "usable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			report, err := InspectProjectStatus(context.Background(), ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt,
				ProjectRoot: project, PackyHome: packyHome, RequireInstalled: test.requireInstalled, RequireUsable: test.requireUsable,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Packs) != 1 {
				t.Fatalf("status packs = %#v", report.Packs)
			}
			status := report.Packs[0]
			if status.Installation != ProjectInstallationAbsent || status.Requirement != test.wantRequirement || status.RequirementSatisfied {
				t.Fatalf("orphan requirement status = %#v", status)
			}
		})
	}
}

func saveIssue797Orphan(t *testing.T, packyHome, projectRoot, packID string, surface pack.Surface) {
	t.Helper()
	rootDigest, err := projectActivationRootDigest(projectRoot)
	if err != nil {
		t.Fatal(err)
	}
	state := projectActivationState{
		SchemaVersion: projectActivationDocumentSchemaVersion, PackID: packID, Version: "1.0.0", Surface: surface,
		ProjectRootDigest: rootDigest, SensitiveLockIdentity: "orphan-lock", Active: true,
	}
	resource := pack.ResourceIdentity{Kind: "instruction", ID: "guidance"}
	detail := receipt.ProjectSensitiveDisclosure{Category: receipt.ProjectActivationTrust, Surface: surface, Resource: resource, Detail: "project-trust"}
	if err := saveProjectActivationRecords(packyHome, projectRoot, state,
		[]ProjectActivationApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved"}},
		[]projectDisclosureApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved", Details: []receipt.ProjectSensitiveDisclosure{detail}}},
	); err != nil {
		t.Fatal(err)
	}
}
