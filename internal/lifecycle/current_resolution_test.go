package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/filelock"
	"github.com/yersonargotev/packy/internal/receipt"
)

func testCatalogRef(commit string) pack.CatalogRef {
	return pack.CatalogRef{Repository: "yersonargotev/packy-catalog", Commit: strings.Repeat(commit, 40)}
}

func TestResolveIntentPackAtUsesExactCurrentSnapshotContract(t *testing.T) {
	ref := testCatalogRef("a")
	catalog := pack.Catalog{
		Snapshots: []pack.SelectedSnapshot{{Ref: ref}},
		Packs:     []pack.Pack{{ID: "current", Version: "2.0.0", CatalogRef: ref}},
	}

	pack, err := catalog.ResolveIntentPackAt(context.Background(), "current", "2.0.0", ref)
	if err != nil {
		t.Fatal(err)
	}
	if pack.ID != "current" || pack.Version != "2.0.0" || pack.CatalogRef != ref {
		t.Fatalf("ResolveIntentPackAt() = %#v", pack)
	}

	_, err = catalog.ResolveIntentPackAt(context.Background(), "current", "1.0.0", ref)
	if err == nil || !strings.Contains(err.Error(), "only catalog-current version 2.0.0 is available") {
		t.Fatalf("version mismatch error = %v", err)
	}
}

func TestIntentPackResolverUsesLoadedCurrentContractWithoutCatalogObservation(t *testing.T) {
	ref := testCatalogRef("a")
	catalog := pack.Catalog{
		Snapshots: []pack.SelectedSnapshot{{Ref: ref}},
		Packs:     []pack.Pack{{ID: "current", Version: "2.0.0", CatalogRef: ref}},
		ValidateSource: func(context.Context) error {
			t.Fatal("current ownership resolution re-observed the catalog")
			return nil
		},
	}
	resolver := catalog.IntentPackResolver()

	pack, err := resolver(context.Background(), "current", "2.0.0", ref)
	if err != nil {
		t.Fatal(err)
	}
	if pack.ID != "current" || pack.Version != "2.0.0" || pack.CatalogRef != ref {
		t.Fatalf("resolver() = %#v", pack)
	}
}

func TestIntentPackResolverRequiresExactCurrentContract(t *testing.T) {
	ref := testCatalogRef("a")
	resolver := (pack.Catalog{
		Snapshots: []pack.SelectedSnapshot{{Ref: ref}},
		Packs:     []pack.Pack{{ID: "current", Version: "2.0.0", CatalogRef: ref}},
	}).IntentPackResolver()

	type contract struct {
		version string
		ref     pack.CatalogRef
	}
	for name, contract := range map[string]contract{
		"missing version":  {"", ref},
		"wrong version":    {"1.0.0", ref},
		"missing catalog":  {"2.0.0", pack.CatalogRef{}},
		"other repository": {"2.0.0", pack.CatalogRef{Repository: "someone/catalog", Commit: ref.Commit}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolver(context.Background(), "current", contract.version, contract.ref)
			if err == nil {
				t.Fatal("resolver accepted an inexact current contract")
			}
		})
	}
}

func TestIntentPackResolverAcceptsExactSyntheticContract(t *testing.T) {
	resolver := (pack.Catalog{Packs: []pack.Pack{{ID: "synthetic", Version: "1.0.0"}}}).IntentPackResolver()
	pack, err := resolver(context.Background(), "synthetic", "1.0.0", pack.CatalogRef{})
	if err != nil {
		t.Fatal(err)
	}
	if pack.ID != "synthetic" || pack.Version != "1.0.0" {
		t.Fatalf("resolver() = %#v", pack)
	}
}

func TestIntentPackResolversDoNotNestLocksAcrossRetainedSnapshots(t *testing.T) {
	snapshotA := testCatalogRef("a")
	snapshotB := testCatalogRef("b")
	bundleA := filepath.Join(t.TempDir(), "bundle")
	bundleB := filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, bundleA, "retained")
	writeCurrentPackFixture(t, bundleB, "retained")

	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	resolver := func(expectedID pack.CatalogRef, targetBundle string) pack.SnapshotResolver {
		return func(ctx context.Context, ref pack.CatalogRef) (string, error) {
			if ref == snapshotA && expectedID == snapshotB {
				return bundleA, nil
			}
			if ref == snapshotB && expectedID == snapshotA {
				return bundleB, nil
			}
			if ref != expectedID {
				return "", errors.New("unexpected snapshot identity")
			}
			ready <- struct{}{}
			select {
			case <-release:
				return targetBundle, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
	}
	catalogA, err := pack.DiscoverRetainedForDurableIntents(context.Background(), []pack.SelectedSnapshot{{Root: bundleA, Ref: snapshotA}}, resolver(snapshotB, bundleB))
	if err != nil {
		t.Fatal(err)
	}
	catalogB, err := pack.DiscoverRetainedForDurableIntents(context.Background(), []pack.SelectedSnapshot{{Root: bundleB, Ref: snapshotB}}, resolver(snapshotA, bundleA))
	if err != nil {
		t.Fatal(err)
	}

	guardA, err := filelock.Acquire(context.Background(), filepath.Dir(bundleA))
	if err != nil {
		t.Fatal(err)
	}
	defer guardA.Release()
	guardB, err := filelock.Acquire(context.Background(), filepath.Dir(bundleB))
	if err != nil {
		t.Fatal(err)
	}
	defer guardB.Release()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	errorsBySnapshot := make(chan error, 2)
	var started sync.WaitGroup
	started.Add(2)
	for _, request := range []struct {
		catalog pack.Catalog
		ref     pack.CatalogRef
	}{{catalogA, snapshotB}, {catalogB, snapshotA}} {
		go func() {
			started.Done()
			started.Wait()
			pack, resolveErr := request.catalog.IntentPackResolver()(ctx, "retained", "1.0.0", request.ref)
			if resolveErr == nil && pack.CatalogRef != request.ref {
				resolveErr = errors.New("resolved the wrong retained snapshot")
			}
			errorsBySnapshot <- resolveErr
		}()
	}
	<-ready
	<-ready
	close(release)
	for range 2 {
		if err := <-errorsBySnapshot; err != nil {
			t.Fatalf("cross-snapshot resolution failed: %v", err)
		}
	}
}

func TestResolveIntentPackAtLoadsExactRetainedSnapshot(t *testing.T) {
	currentSnapshot := testCatalogRef("a")
	retainedSnapshot := testCatalogRef("b")
	retainedBundle := filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, retainedBundle, "retained")
	catalog := pack.Catalog{
		Snapshots: []pack.SelectedSnapshot{{Ref: currentSnapshot}},
		Packs:     []pack.Pack{{ID: "retained", Version: "2.0.0", CatalogRef: currentSnapshot}},
		ResolveSnapshot: func(_ context.Context, ref pack.CatalogRef) (string, error) {
			if ref != retainedSnapshot {
				t.Fatalf("ref = %+v; want %+v", ref, retainedSnapshot)
			}
			return retainedBundle, nil
		},
	}

	pack, err := catalog.IntentPackResolver()(context.Background(), "retained", "1.0.0", retainedSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Version != "1.0.0" || pack.CatalogRef != retainedSnapshot {
		t.Fatalf("ResolveIntentPackAt() = %#v", pack)
	}
	wantPackRoot := filepath.Join(retainedBundle, "packs", "retained")
	if got := pack.Resources[0].CatalogRootOr("fallback"); got != wantPackRoot {
		t.Fatalf("CatalogRootOr() = %q; want retained Pack root %q", got, wantPackRoot)
	}
	_, err = catalog.IntentPackResolver()(context.Background(), "retained", "", retainedSnapshot)
	if err == nil || !strings.Contains(err.Error(), "no exact retained ownership contract") {
		t.Fatalf("snapshot resolver accepted missing receipt version: %v", err)
	}
}

func TestResourceCatalogRootOrFallsBackForSyntheticResource(t *testing.T) {
	if got := (pack.Resource{}).CatalogRootOr("synthetic-root"); got != "synthetic-root" {
		t.Fatalf("CatalogRootOr() = %q", got)
	}
}

func TestResolveIntentPackAtKeysRetainedSnapshotsByRepository(t *testing.T) {
	current := testCatalogRef("a")
	sameCommitElsewhere := pack.CatalogRef{Repository: "someone/catalog", Commit: current.Commit}
	bundle := filepath.Join(t.TempDir(), "bundle")
	writeCurrentPackFixture(t, bundle, "retained")
	var requested []pack.CatalogRef
	catalog := pack.Catalog{
		Snapshots: []pack.SelectedSnapshot{{Ref: current}, {Ref: pack.CatalogRef{Repository: sameCommitElsewhere.Repository, Commit: strings.Repeat("b", 40)}}},
		Packs:     []pack.Pack{{ID: "retained", Version: "2.0.0", CatalogRef: current}},
		ResolveSnapshot: func(_ context.Context, ref pack.CatalogRef) (string, error) {
			requested = append(requested, ref)
			return bundle, nil
		},
	}

	pack, err := catalog.ResolveIntentPackAt(context.Background(), "retained", "1.0.0", sameCommitElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if pack.CatalogRef != sameCommitElsewhere || len(requested) != 1 || requested[0] != sameCommitElsewhere {
		t.Fatalf("pack = %+v, resolved %+v; want the retained snapshot of %s", pack.CatalogRef, requested, sameCommitElsewhere.Repository)
	}
}

func TestRetainedCatalogRejectsReceiptWithoutCatalogRef(t *testing.T) {
	catalog := pack.Catalog{Snapshots: []pack.SelectedSnapshot{{Ref: testCatalogRef("a")}}}
	_, err := catalog.ResolveIntentPackAt(context.Background(), "legacy", "1.0.0", pack.CatalogRef{})
	if err == nil || !strings.Contains(err.Error(), "names no catalog") || !strings.Contains(err.Error(), "docs/catalog-adoption.md") || strings.Contains(err.Error(), "reset") {
		t.Fatalf("resolveIntentPackAt() error = %v", err)
	}
}

func TestActivationRefusesAReceiptFromAnotherCatalog(t *testing.T) {
	ctx := context.Background()
	official := testCatalogRef("a")
	elsewhere := pack.CatalogRef{Repository: "someone/catalog", Commit: official.Commit}
	store := receipt.NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	explicit := true
	intent := receipt.ActivationIntent{PackID: "app", Version: "1.0.0", CatalogRef: elsewhere, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, Explicit: &explicit}
	if _, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent}}); err != nil {
		t.Fatal(err)
	}
	p := pack.Pack{ID: "app", Version: "1.0.0", CatalogRef: official, Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	deps := Deps{Catalog: pack.Catalog{Snapshots: []pack.SelectedSnapshot{{Ref: official}}, Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{}}}

	if _, err := Preview(ctx, deps, ActivationRequest{PackID: "app", Surface: pack.SurfaceAgents}); err == nil || !strings.Contains(err.Error(), "installed from catalog someone/catalog") {
		t.Fatalf("activate over a receipt from another catalog = %v", err)
	}
	if _, err := PreviewUpdate(ctx, deps, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents}); err == nil || !strings.Contains(err.Error(), "installed from catalog someone/catalog") {
		t.Fatalf("update over a receipt from another catalog = %v", err)
	}
}
