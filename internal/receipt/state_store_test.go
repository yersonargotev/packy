package receipt_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

const catalogBoundReceipt = `{"schema_version":2,"revision":1,"receipts":[{"pack":{"id":"shared","version":"1.0.0","catalog_repository":"yersonargotev/packy-catalog","catalog_snapshot":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"surface":"agents","readiness_obligations":[],"external_requirements":[],"selection":{"mode":"all","roots":[]},"resources":[{"kind":"skill","id":"guide"}],"projections":[]}]}`

func TestFileActivationStoreBindsReceiptsToTheirCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packs.json")
	if err := os.WriteFile(path, []byte(catalogBoundReceipt), 0o600); err != nil {
		t.Fatal(err)
	}
	store := receipt.NewFileActivationStore(path)
	state, err := store.LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err != nil {
		t.Fatal(err)
	}
	want := pack.CatalogRef{Repository: "yersonargotev/packy-catalog", Commit: strings.Repeat("a", 40)}
	if state.Intent.CatalogRef != want {
		t.Fatalf("loaded intent catalog = %+v; want %+v", state.Intent.CatalogRef, want)
	}
	if _, err := store.SaveSnapshot(context.Background(), pack.SurfaceAgents, 1, state); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var written struct {
		SchemaVersion int `json:"schema_version"`
		Receipts      []struct {
			Pack map[string]string `json:"pack"`
		} `json:"receipts"`
	}
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatal(err)
	}
	if written.SchemaVersion != 2 || len(written.Receipts) != 1 || written.Receipts[0].Pack["catalog_repository"] != want.Repository || written.Receipts[0].Pack["catalog_snapshot"] != want.Commit {
		t.Fatalf("saved receipts = %s", data)
	}
}

func TestFileActivationStoreParsesTheCatalogRepository(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packs.json")
	if err := os.WriteFile(path, []byte(strings.Replace(catalogBoundReceipt, "yersonargotev/packy-catalog", "YersonArgotev/Packy-Catalog", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := receipt.NewFileActivationStore(path).LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err != nil || state.Intent.CatalogRef.Repository != "yersonargotev/packy-catalog" {
		t.Fatalf("loaded mixed-case catalog = %+v, %v", state.Intent.CatalogRef, err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(catalogBoundReceipt, "yersonargotev/packy-catalog", "yersonargotev/../catalog", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := receipt.NewFileActivationStore(path).LoadSnapshot(context.Background(), pack.SurfaceAgents); err == nil || !strings.Contains(err.Error(), "is not a GitHub owner/repo") {
		t.Fatalf("store accepted an invalid catalog repository: %v", err)
	}
}

func TestFileActivationStoreRejectsEarlierReceiptsWithAdoptionGuidance(t *testing.T) {
	for name, test := range map[string]struct {
		document     string
		wantGuidance bool
	}{
		"schema version 1":   {`{"schema_version":1,"revision":1,"receipts":[{"pack":{"id":"shared","version":"1.0.0","catalog_snapshot":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"surface":"agents","readiness_obligations":[],"external_requirements":[],"selection":{"mode":"all","roots":[]},"resources":[],"projections":[]}]}`, true},
		"incomplete catalog": {strings.Replace(catalogBoundReceipt, `"catalog_repository":"yersonargotev/packy-catalog",`, "", 1), false},
	} {
		document := test.document
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "packs.json")
			if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := receipt.NewFileActivationStore(path).LoadSnapshot(context.Background(), pack.SurfaceAgents)
			if err == nil {
				t.Fatal("store accepted a receipt that does not name its catalog")
			}
			if test.wantGuidance && !strings.Contains(err.Error(), "docs/catalog-adoption.md") {
				t.Fatalf("earlier receipt error names no adoption guidance: %v", err)
			}
			if data, readErr := os.ReadFile(path); readErr != nil || !bytes.Equal(data, []byte(document)) {
				t.Fatalf("rejected receipts changed: %q %v", data, readErr)
			}
		})
	}
}

func TestFileActivationStoreAcceptsAnEmptyEarlierReceiptDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packs.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"revision":4,"receipts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := receipt.NewFileActivationStore(path).LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err != nil || state.Intent.PackID != "" {
		t.Fatalf("empty earlier receipts = %+v, %v; want no installed Pack", state.Intent, err)
	}
}

func activationStoreAdapters() map[string]func(*testing.T) lifecycle.ActivationStore {
	return map[string]func(*testing.T) lifecycle.ActivationStore{
		"file": func(t *testing.T) lifecycle.ActivationStore {
			return receipt.NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
		},
		"memory": func(*testing.T) lifecycle.ActivationStore { return receipt.NewMemoryActivationStore() },
	}
}

func receiptIntent(packID string, surface pack.Surface, active bool) receipt.ActivationIntent {
	return receipt.ActivationIntent{
		PackID: packID, Surface: surface, Version: "1.0.0", Active: active,
		CatalogRef: pack.CatalogRef{Repository: "yersonargotev/packy-catalog", Commit: strings.Repeat("a", 40)},
		Selection:  pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}},
		Resources:  []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}},
	}
}

func receiptOwnership(packID string, surface pack.Surface) receipt.ProjectionOwnership {
	return receipt.ProjectionOwnership{
		ID: "surface:" + string(surface) + ":instruction:" + packID, ProjectionID: "instruction:" + packID,
		Target: "/home/" + packID + ".md", Fingerprint: strings.Repeat("b", 64), PackID: packID, Surface: surface,
	}
}

func assertReceiptIntents(t *testing.T, state receipt.ActivationState, revision int, packIDs ...string) {
	t.Helper()
	if len(state.Intents) != len(packIDs) {
		t.Fatalf("loaded intents = %+v; want Packs %v", state.Intents, packIDs)
	}
	for i, packID := range packIDs {
		intent := state.Intents[i]
		want := receiptIntent(packID, intent.Surface, true)
		if intent.PackID != packID || intent.Version != want.Version || intent.CatalogRef != want.CatalogRef || !intent.Active || intent.Revision != revision ||
			intent.Selection.Mode != pack.SelectionAll || !slices.Equal(intent.Resources, want.Resources) || intent.Explicit == nil || !*intent.Explicit {
			t.Fatalf("loaded intent %d = %+v; want active explicit %s at revision %d", i, intent, packID, revision)
		}
	}
}

func TestActivationStoresKeepOnlyActiveReceiptsAndTheirProjections(t *testing.T) {
	for name, open := range activationStoreAdapters() {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := open(t)
			empty, err := store.LoadSnapshot(ctx, pack.SurfaceAgents)
			if err != nil || len(empty.Intents) != 0 || len(empty.Ownership) != 0 {
				t.Fatalf("empty store snapshot = %+v, %v", empty, err)
			}
			active, inactive := receiptIntent("active", pack.SurfaceAgents, true), receiptIntent("inactive", pack.SurfaceAgents, false)
			state := receipt.ActivationState{
				Intent: active, Intents: []receipt.ActivationIntent{inactive, active},
				Ownership: []receipt.ProjectionOwnership{receiptOwnership("active", pack.SurfaceAgents), receiptOwnership("inactive", pack.SurfaceAgents)},
			}
			revision, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, state)
			if err != nil || revision != 1 {
				t.Fatalf("first save = %d, %v; want revision 1", revision, err)
			}
			loaded, err := store.LoadSnapshot(ctx, pack.SurfaceAgents)
			if err != nil {
				t.Fatal(err)
			}
			assertReceiptIntents(t, loaded, 1, "active")
			if want := []receipt.ProjectionOwnership{receiptOwnership("active", pack.SurfaceAgents)}; !reflect.DeepEqual(loaded.Ownership, want) {
				t.Fatalf("loaded ownership = %+v; want %+v", loaded.Ownership, want)
			}
		})
	}
}

func TestActivationStoresRefuseAStaleDocumentRevision(t *testing.T) {
	for name, open := range activationStoreAdapters() {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := open(t)
			intent := receiptIntent("first", pack.SurfaceAgents, true)
			if _, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent}}); err != nil {
				t.Fatal(err)
			}
			stale := receiptIntent("stale", pack.SurfaceAgents, true)
			revision, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, receipt.ActivationState{Intent: stale, Intents: []receipt.ActivationIntent{stale}})
			if !errors.Is(err, receipt.ErrStalePlan) || revision != 1 {
				t.Fatalf("stale save = %d, %v; want revision 1 and a stale plan", revision, err)
			}
			loaded, err := store.LoadSnapshot(ctx, pack.SurfaceAgents)
			if err != nil {
				t.Fatal(err)
			}
			assertReceiptIntents(t, loaded, 1, "first")
		})
	}
}

func TestActivationStoresKeepEachSurfaceReceipts(t *testing.T) {
	for name, open := range activationStoreAdapters() {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := open(t)
			agents := receiptIntent("agents-pack", pack.SurfaceAgents, true)
			if _, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 0, receipt.ActivationState{Intent: agents, Intents: []receipt.ActivationIntent{agents}, Ownership: []receipt.ProjectionOwnership{receiptOwnership("agents-pack", pack.SurfaceAgents)}}); err != nil {
				t.Fatal(err)
			}
			claude, err := store.LoadSnapshot(ctx, pack.SurfaceClaude)
			if err != nil || len(claude.Intents) != 0 || len(claude.Ownership) != 1 {
				t.Fatalf("claude snapshot = %+v, %v; want no intents and the agents projection", claude, err)
			}
			claude.Intent = receiptIntent("claude-pack", pack.SurfaceClaude, true)
			claude.Intents = []receipt.ActivationIntent{claude.Intent}
			claude.Ownership = append(claude.Ownership, receiptOwnership("claude-pack", pack.SurfaceClaude))
			if revision, err := store.SaveSnapshot(ctx, pack.SurfaceClaude, 1, claude); err != nil || revision != 2 {
				t.Fatalf("claude save = %d, %v; want revision 2", revision, err)
			}
			for surface, packID := range map[pack.Surface]string{pack.SurfaceAgents: "agents-pack", pack.SurfaceClaude: "claude-pack"} {
				loaded, err := store.LoadSnapshot(ctx, surface)
				if err != nil {
					t.Fatal(err)
				}
				assertReceiptIntents(t, loaded, 2, packID)
				if want := []receipt.ProjectionOwnership{receiptOwnership("agents-pack", pack.SurfaceAgents), receiptOwnership("claude-pack", pack.SurfaceClaude)}; !reflect.DeepEqual(loaded.Ownership, want) {
					t.Fatalf("%s ownership = %+v; want %+v", surface, loaded.Ownership, want)
				}
			}
			if _, err := store.SaveSnapshot(ctx, pack.SurfaceAgents, 2, receipt.ActivationState{Ownership: []receipt.ProjectionOwnership{receiptOwnership("claude-pack", pack.SurfaceClaude)}}); err != nil {
				t.Fatal(err)
			}
			if loaded, err := store.LoadSnapshot(ctx, pack.SurfaceAgents); err != nil || len(loaded.Intents) != 0 {
				t.Fatalf("deactivated agents snapshot = %+v, %v", loaded, err)
			}
			loaded, err := store.LoadSnapshot(ctx, pack.SurfaceClaude)
			if err != nil {
				t.Fatal(err)
			}
			assertReceiptIntents(t, loaded, 3, "claude-pack")
		})
	}
}

func TestActivationStoresRejectAnUnknownSurface(t *testing.T) {
	for name, open := range activationStoreAdapters() {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			if _, err := store.LoadSnapshot(context.Background(), "codex"); err == nil {
				t.Fatal("load accepted an unknown surface")
			}
			if _, err := store.SaveSnapshot(context.Background(), "codex", 0, receipt.ActivationState{}); err == nil {
				t.Fatal("save accepted an unknown surface")
			}
		})
	}
}
