package capabilitypack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testAcmeRef(commit string) CatalogRef {
	return CatalogRef{Repository: "acme/packs", Commit: strings.Repeat(commit, 40)}
}

func TestCatalogSpansEverySelectedSnapshot(t *testing.T) {
	official, acme, retained := testCatalogRef("a"), testAcmeRef("c"), testAcmeRef("b")
	officialRoot, acmeRoot, retainedRoot := filepath.Join(t.TempDir(), "bundle"), filepath.Join(t.TempDir(), "bundle"), filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, officialRoot, "alpha")
	writeCurrentPackFixture(t, acmeRoot, "beta")
	writeCurrentPackFixture(t, retainedRoot, "beta")
	roots := map[CatalogRef]string{official: officialRoot, acme: acmeRoot, retained: retainedRoot}
	catalog, err := DiscoverRetainedForDurableIntents(context.Background(), []SelectedSnapshot{{Root: officialRoot, Ref: official}, {Root: acmeRoot, Ref: acme}}, func(_ context.Context, ref CatalogRef) (string, error) {
		if root, ok := roots[ref]; ok {
			return root, nil
		}
		return "", errors.New("unknown snapshot")
	})
	if err != nil {
		t.Fatal(err)
	}

	packs, err := catalog.ListCurrent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(packs) != 2 || packs[0].ID != "alpha" || packs[0].CatalogRef != official || packs[1].ID != "beta" || packs[1].CatalogRef != acme {
		t.Fatalf("ListCurrent() = %+v", packs)
	}
	beta, err := catalog.Show(context.Background(), "beta")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := beta.Resources[0].CatalogRootOr("fallback"), filepath.Join(acmeRoot, "packs", "beta"); got != want {
		t.Fatalf("beta resource root = %q, want %q", got, want)
	}
	resolve := catalog.IntentPackResolver()
	for id, ref := range map[string]CatalogRef{"alpha": official, "beta": acme} {
		if pack, err := resolve(context.Background(), id, "1.0.0", ref); err != nil || pack.CatalogRef != ref {
			t.Fatalf("resolver(%s, %s) = %+v, %v", id, ref.Label(), pack.CatalogRef, err)
		}
	}
	if pack, err := catalog.ResolveIntentPackAt(context.Background(), "beta", "1.0.0", retained); err != nil || pack.CatalogRef != retained {
		t.Fatalf("ResolveIntentPackAt(retained acme snapshot) = %+v, %v", pack.CatalogRef, err)
	}
	if _, err := catalog.ResolveIntentPackAt(context.Background(), "alpha", "1.0.0", acme); err == nil || !strings.Contains(err.Error(), "is not in Catalog Snapshot acme/packs@") {
		t.Fatalf("ResolveIntentPackAt(alpha from acme) = %v", err)
	}
	if _, err := catalog.ResolveIntentPackAt(context.Background(), "gamma", "1.0.0", CatalogRef{Repository: "gone/packs", Commit: official.Commit}); err == nil || !strings.Contains(err.Error(), "catalog gone/packs, which is not registered") || !strings.Contains(err.Error(), "packy catalog add gone/packs") {
		t.Fatalf("ResolveIntentPackAt(unregistered catalog) = %v", err)
	}
}

func TestCatalogObservationReadsOneCatalogGeneration(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "bundle")
	manifest := filepath.Join(writeCurrentPackFixture(t, root, "alpha"), "pack.json")
	catalog, err := DiscoverValidatedForDurableIntents(ctx, root, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(original), `"description": "Example Pack"`, `"description": "Changed Pack"`, 1)
	_, err = withCatalogObservation(ctx, newEngine(Deps{Catalog: catalog}), func(locked engine) (bool, error) {
		if err := os.WriteFile(manifest, []byte(changed), 0o600); err != nil {
			return false, err
		}
		pack, err := locked.Catalog.Show(ctx, "alpha")
		if err != nil {
			return false, err
		}
		if pack.Description != "Example Pack" {
			t.Fatalf("Show inside the observation = %q, want the observed generation", pack.Description)
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pack, err := catalog.Show(ctx, "alpha"); err != nil || pack.Description != "Changed Pack" {
		t.Fatalf("Show in the next observation = %q, %v; want the new generation", pack.Description, err)
	}
}

func TestCatalogRejectsAPackIDInTwoSelectedSnapshots(t *testing.T) {
	officialRoot, acmeRoot := filepath.Join(t.TempDir(), "bundle"), filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, officialRoot, "shared")
	writeCurrentPackFixture(t, acmeRoot, "shared")
	resolver := func(_ context.Context, ref CatalogRef) (string, error) {
		if ref.Repository == "acme/packs" {
			return acmeRoot, nil
		}
		return officialRoot, nil
	}
	_, err := DiscoverRetainedForDurableIntents(context.Background(), []SelectedSnapshot{{Root: officialRoot, Ref: testCatalogRef("a")}, {Root: acmeRoot, Ref: testAcmeRef("c")}}, resolver)
	if err == nil || !strings.Contains(err.Error(), `Pack "shared" is in both catalog yersonargotev/packy-catalog and catalog acme/packs`) {
		t.Fatalf("Discover over a Pack ID in two catalogs = %v", err)
	}
}

func TestUpdateLooksOnlyInTheReceiptCatalog(t *testing.T) {
	ctx := context.Background()
	official, acme, acmeCurrent := testCatalogRef("a"), testAcmeRef("c"), testAcmeRef("d")
	retainedRoot := filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, retainedRoot, "app")
	store := NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	explicit := true
	intent := ActivationIntent{PackID: "app", Version: "1.0.0", CatalogRef: acme, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}, Explicit: &explicit}
	if _, err := store.SaveSnapshot(ctx, SurfaceAgents, 0, ActivationState{Intent: intent, Intents: []ActivationIntent{intent}}); err != nil {
		t.Fatal(err)
	}
	pack := Pack{ID: "app", Version: "2.0.0", CatalogRef: official, Surfaces: []Surface{SurfaceAgents}, Resources: []Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	resolveSnapshot := func(_ context.Context, ref CatalogRef) (string, error) {
		if ref != acme {
			return "", errors.New("unknown snapshot")
		}
		return retainedRoot, nil
	}
	deps := Deps{Catalog: Catalog{Snapshots: []SelectedSnapshot{{Ref: official}, {Ref: acmeCurrent}}, Packs: []Pack{pack}, ResolveSnapshot: resolveSnapshot}, Receipts: store, Adapters: map[Surface]SurfaceAdapter{SurfaceAgents: &fakeSurfaceAdapter{}}}

	_, err := PreviewUpdate(ctx, deps, UpdateRequest{PackID: "app", Surface: SurfaceAgents})
	if err == nil || !strings.Contains(err.Error(), "installed from catalog acme/packs, and updates look only in that catalog") || !strings.Contains(err.Error(), "packy deactivate app --surface agents") {
		t.Fatalf("update over a Pack ID that moved to another catalog = %v", err)
	}
	if _, err := Preview(ctx, deps, ActivationRequest{PackID: "app", Surface: SurfaceAgents}); err == nil || !strings.Contains(err.Error(), "to install it from yersonargotev/packy-catalog, run `packy deactivate app --surface agents`") {
		t.Fatalf("activate over a Pack ID that moved to another catalog = %v", err)
	}
	status, err := ActiveStatus(ctx, deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Entries) != 1 || status.Entries[0].InspectionFailed || status.Entries[0].CatalogCurrent || status.Entries[0].UpdateAvailable || status.Entries[0].Pack.CatalogRef != acme {
		t.Fatalf("status follows the Pack ID into another catalog: %+v", status.Entries)
	}
}

func TestActivationRefusesAReceiptWithoutACatalog(t *testing.T) {
	ctx := context.Background()
	official := testCatalogRef("a")
	store := NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	explicit := true
	intent := ActivationIntent{PackID: "app", Version: "1.0.0", Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}, Explicit: &explicit}
	if _, err := store.SaveSnapshot(ctx, SurfaceAgents, 0, ActivationState{Intent: intent, Intents: []ActivationIntent{intent}}); err != nil {
		t.Fatal(err)
	}
	pack := Pack{ID: "app", Version: "1.0.0", CatalogRef: official, Surfaces: []Surface{SurfaceAgents}, Resources: []Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	deps := Deps{Catalog: Catalog{Snapshots: []SelectedSnapshot{{Ref: official}}, Packs: []Pack{pack}}, Receipts: store, Adapters: map[Surface]SurfaceAdapter{SurfaceAgents: &fakeSurfaceAdapter{}}}
	if _, err := Preview(ctx, deps, ActivationRequest{PackID: "app", Surface: SurfaceAgents}); err == nil || !strings.Contains(err.Error(), "names no catalog") {
		t.Fatalf("activate over a receipt without a catalog = %v", err)
	}
	if _, err := PreviewUpdate(ctx, deps, UpdateRequest{PackID: "app", Surface: SurfaceAgents}); err == nil || !strings.Contains(err.Error(), "names no catalog") {
		t.Fatalf("update over a receipt without a catalog = %v", err)
	}
}

// Retained Catalog Snapshots are immutable, so every observation of a Catalog
// discovered from them serves the Packs it discovered.
func TestRetainedCatalogServesTheGenerationItDiscovered(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "bundle")
	manifest := filepath.Join(writeCurrentPackFixture(t, root, "alpha"), "pack.json")
	resolved := 0
	catalog, err := DiscoverRetainedForDurableIntents(ctx, []SelectedSnapshot{{Root: root, Ref: testCatalogRef("a")}}, func(context.Context, CatalogRef) (string, error) {
		resolved++
		return root, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(original), "\"description\": \"Example Pack\"", "\"description\": \"Changed Pack\"", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	before := resolved
	if pack, err := catalog.Show(ctx, "alpha"); err != nil || pack.Description != "Example Pack" {
		t.Fatalf("Show in the next observation = %q, %v; want the discovered generation", pack.Description, err)
	}
	if packs, err := catalog.ListCurrent(ctx); err != nil || len(packs) != 1 || packs[0].Description != "Example Pack" {
		t.Fatalf("ListCurrent in the next observation = %+v, %v; want the discovered generation", packs, err)
	}
	if resolved == before {
		t.Fatal("a later observation did not resolve the retained snapshot through the resolver again")
	}
}
