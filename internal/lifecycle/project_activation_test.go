package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestProjectActivationRecognizesEverySupportedSurface(t *testing.T) {
	deps := Deps{Catalog: pack.Catalog{}}
	for _, surface := range []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude} {
		_, err := PreviewProjectActivation(context.Background(), deps, ProjectActivationRequest{Surface: surface})
		if err == nil || strings.Contains(err.Error(), "supports only") {
			t.Fatalf("%s activation qualification error = %v", surface, err)
		}
	}
}

func TestProjectActivationIdentityIsCanonicalAndCheckoutLocal(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	if err := os.MkdirAll(filepath.Join(first, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(second, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "first-link")
	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "packy-home")
	canonical, err := projectActivationDirectory(home, first)
	if err != nil {
		t.Fatal(err)
	}
	equivalent, err := projectActivationDirectory(home, filepath.Join(link, "nested", ".."))
	if err != nil {
		t.Fatal(err)
	}
	separate, err := projectActivationDirectory(home, second)
	if err != nil {
		t.Fatal(err)
	}
	if canonical != equivalent {
		t.Fatalf("equivalent checkout paths have different identities: %q != %q", canonical, equivalent)
	}
	if canonical == separate {
		t.Fatal("separate checkouts shared personal activation identity")
	}

	moved := filepath.Join(root, "moved")
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	movedIdentity, err := projectActivationDirectory(home, moved)
	if err != nil {
		t.Fatal(err)
	}
	if movedIdentity == canonical {
		t.Fatal("moved checkout retained personal activation identity")
	}
}

func TestProjectActivationIdentityIsSurfaceScoped(t *testing.T) {
	resource := pack.ResourceIdentity{Kind: "agent", ID: "memory"}
	lock := ProjectLockProposal{
		Sensitive: []receipt.ProjectSensitiveDisclosure{
			{Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceAgents, Resource: resource, Detail: "agents-role"},
			{Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceClaude, Resource: resource, Detail: "claude-role"},
		},
		Bindings: []receipt.LifecycleBinding{
			{Surface: pack.SurfaceAgents, Kind: resource.Kind, ID: resource.ID, Projection: "agent"},
			{Surface: pack.SurfaceClaude, Kind: resource.Kind, ID: resource.ID, Projection: "agent"},
		},
		Projections: []ProjectProjectionPlan{
			{Resource: resource, Target: ".agents/config.toml", OwnerPack: "pack", Surface: pack.SurfaceAgents, Command: "agents-command"},
			{Resource: resource, Target: "claude.json", OwnerPack: "pack", Surface: pack.SurfaceClaude, Command: "claude-command"},
		},
	}
	categories := projectActivationCategories(lock, pack.SurfaceAgents)
	if len(categories) != 1 || len(categories[0].Details) != 1 {
		t.Fatalf("Agents categories included the wrong surface: %+v", categories)
	}
	original := projectSensitiveLockIdentity(lock, categories)
	lock.Projections[1].Command = "changed-claude-command"
	if changed := projectSensitiveLockIdentity(lock, categories); changed != original {
		t.Fatal("Claude-only change invalidated Agents consent")
	}
	lock.Projections[0].Command = "changed-agents-command"
	if changed := projectSensitiveLockIdentity(lock, categories); changed == original {
		t.Fatal("Agents-sensitive change retained Agents consent")
	}
}

func TestProjectActivationDocumentsAreSurfaceScoped(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	rootDigest, err := projectActivationRootDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	approval := []ProjectActivationApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved"}}
	for _, surface := range []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude} {
		disclosures := []projectDisclosureApproval{{Category: receipt.ProjectActivationTrust, Digest: "approved", Details: []receipt.ProjectSensitiveDisclosure{{Category: receipt.ProjectActivationTrust, Surface: surface, Resource: pack.ResourceIdentity{Kind: "agent", ID: "memory"}, Detail: "permission:filesystem"}}}}
		state := projectActivationState{SchemaVersion: projectActivationDocumentSchemaVersion, PackID: "pack", Version: "1.0.0", Surface: surface, ProjectRootDigest: rootDigest, SensitiveLockIdentity: "lock-" + string(surface)}
		if err := saveProjectActivationRecords(home, root, state, approval, disclosures); err != nil {
			t.Fatal(err)
		}
	}
	for _, surface := range []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude} {
		document, exists, err := loadProjectActivationDocumentForSurface(home, root, "pack", surface)
		if err != nil || !exists || document.State.Surface != surface || document.SensitiveLockIdentity != "lock-"+string(surface) {
			t.Fatalf("%s document = %+v exists=%v err=%v", surface, document, exists, err)
		}
	}
}

func TestProjectSensitiveDisclosuresIncludeEveryResourceToolRequirement(t *testing.T) {
	p := pack.Pack{Resources: []pack.Resource{
		{Kind: "skill", ID: "helper", RequiresTools: []string{"helper-cli"}},
		{Kind: "agent", ID: "reviewer", RequiresTools: []string{"review-cli"}},
	}}

	disclosures := projectSensitiveDisclosures(p, pack.SurfaceAgents)
	want := []receipt.ProjectSensitiveDisclosure{
		{Category: receipt.ProjectActivationExternalRequirements, Surface: pack.SurfaceAgents, Resource: pack.ResourceIdentity{Kind: "agent", ID: "reviewer"}, Detail: "tool:review-cli"},
		{Category: receipt.ProjectActivationExternalRequirements, Surface: pack.SurfaceAgents, Resource: pack.ResourceIdentity{Kind: "skill", ID: "helper"}, Detail: "tool:helper-cli"},
	}
	if len(disclosures) != len(want) {
		t.Fatalf("resource tool disclosures = %+v, want %+v", disclosures, want)
	}
	for i := range want {
		if disclosures[i] != want[i] {
			t.Fatalf("resource tool disclosure %d = %+v, want %+v", i, disclosures[i], want[i])
		}
	}
}

func TestProjectSensitiveDisclosuresIncludeUnmatchedPackToolRequirement(t *testing.T) {
	p := pack.Pack{
		ID:       "helper-pack",
		Requires: pack.Requirements{Tools: []string{"pack-cli"}},
		Resources: []pack.Resource{
			{Kind: "skill", ID: "helper"},
		},
	}

	disclosures := projectSensitiveDisclosures(p, pack.SurfaceAgents)
	want := receipt.ProjectSensitiveDisclosure{
		Category: receipt.ProjectActivationExternalRequirements,
		Surface:  pack.SurfaceAgents,
		Resource: pack.ResourceIdentity{Kind: "pack", ID: "helper-pack"},
		Detail:   "tool:pack-cli",
	}
	if len(disclosures) != 1 || disclosures[0] != want {
		t.Fatalf("pack tool disclosures = %+v, want %+v", disclosures, want)
	}
}

func TestProjectActivationRejectsEarlierStateWithAdoptionGuidance(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	directory, err := projectActivationDirectory(home, project)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, projectActivationStateFile("app", pack.SurfaceAgents))
	earlier := []byte(`{"schema_version":1,"state":{"schema_version":1,"pack_id":"app","version":"1.0.0","catalog_snapshot":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","surface":"agents","project_root_digest":"digest","sensitive_lock_identity":"lock","active":true},"approvals":[],"receipts":[],"sensitive_lock_identity":"lock"}`)
	if err := os.WriteFile(path, earlier, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = loadProjectActivationDocumentForSurface(home, project, "app", pack.SurfaceAgents)
	if err == nil || !strings.Contains(err.Error(), "docs/catalog-adoption.md") {
		t.Fatalf("earlier personal project activation error = %v", err)
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != string(earlier) {
		t.Fatalf("rejected personal project activation changed: %q %v", data, readErr)
	}
}
