package lifecycle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

func writeProjectLockWithCatalog(t *testing.T, ref pack.CatalogRef) string {
	t.Helper()
	data, err := json.Marshal(ProjectLockProposal{
		SchemaVersion: projectLockSchemaVersion,
		Receipts: []receipt.InstalledPackReceipt{{
			Pack: receipt.InstalledPackIdentity{ID: "app", Version: "1.0.0", CatalogRef: ref}, Surface: pack.SurfaceAgents,
			ReadinessObligations: []pack.ReadinessObligation{}, ExternalRequirements: []string{},
			Selection:   pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
			Resources:   []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}},
			Projections: []receipt.InstalledProjection{{ID: "skill:guide", Target: ".agents/skills/guide", Digest: strings.Repeat("a", 64), FileMode: 0o755}},
			Sensitive:   []receipt.ProjectSensitiveDisclosure{},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "packy.lock.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestReadExistingProjectLockCanonicalizesTheCatalogRepository(t *testing.T) {
	commit := strings.Repeat("a", 40)
	lock, exists, err := readExistingProjectLock(projectcontract.Files{}, writeProjectLockWithCatalog(t, pack.CatalogRef{Repository: "YersonArgotev/Packy-Catalog", Commit: commit}))
	if err != nil || !exists {
		t.Fatalf("readExistingProjectLock() = %v, %v", exists, err)
	}
	if want := (pack.CatalogRef{Repository: "yersonargotev/packy-catalog", Commit: commit}); lock.Receipts[0].Pack.CatalogRef != want {
		t.Fatalf("lock catalog = %+v; want %+v", lock.Receipts[0].Pack.CatalogRef, want)
	}
	if _, _, err := readExistingProjectLock(projectcontract.Files{}, writeProjectLockWithCatalog(t, pack.CatalogRef{Repository: "not a repository", Commit: commit})); err == nil || !strings.Contains(err.Error(), "is not a GitHub owner/repo") {
		t.Fatalf("lock with an invalid catalog repository = %v", err)
	}
}

func TestProjectLockFromCatalogFindsLockedPacksOfTheCatalog(t *testing.T) {
	root := writeProjectLockWithCatalog(t, pack.CatalogRef{Repository: "Acme/Packs", Commit: strings.Repeat("c", 40)})
	locked, err := ProjectLockFromCatalog(projectcontract.Files{}, root, "acme/packs")
	if err != nil || len(locked) != 1 || locked[0].PackID != "app" || locked[0].Surface != pack.SurfaceAgents || locked[0].Version != "1.0.0" {
		t.Fatalf("ProjectLockFromCatalog() = %+v, %v", locked, err)
	}
	if locked, err := ProjectLockFromCatalog(projectcontract.Files{}, root, "other/packs"); err != nil || len(locked) != 0 {
		t.Fatalf("ProjectLockFromCatalog() of another catalog = %+v, %v", locked, err)
	}
	if locked, err := ProjectLockFromCatalog(projectcontract.Files{}, t.TempDir(), "acme/packs"); err != nil || len(locked) != 0 {
		t.Fatalf("ProjectLockFromCatalog() without a lock = %+v, %v", locked, err)
	}
	if err := os.WriteFile(filepath.Join(root, "packy.lock.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectLockFromCatalog(projectcontract.Files{}, root, "acme/packs"); err == nil {
		t.Fatal("ProjectLockFromCatalog() accepted an invalid lock")
	}
}

func TestReadExistingProjectLockRejectsAnUnpairedCatalogReference(t *testing.T) {
	for name, ref := range map[string]pack.CatalogRef{
		"repository without snapshot": {Repository: "yersonargotev/packy-catalog"},
		"snapshot without repository": {Commit: strings.Repeat("a", 40)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := readExistingProjectLock(projectcontract.Files{}, writeProjectLockWithCatalog(t, ref)); err == nil || !strings.Contains(err.Error(), "incomplete catalog reference") {
				t.Fatalf("lock with %s = %v", name, err)
			}
		})
	}
}
