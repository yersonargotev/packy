package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/filelock"
)

func TestValidatedCatalogRejectsSourceBeforeManifestDiscovery(t *testing.T) {
	root := t.TempDir()
	rejected := errors.New("unadmitted source")
	_, err := pack.DiscoverValidatedForDurableIntents(context.Background(), root, func(context.Context) error { return rejected })
	if !errors.Is(err, rejected) {
		t.Fatalf("discovery error = %v; want source rejection before missing catalog", err)
	}
}

func TestValidatedCatalogRevalidatesEveryObservation(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(filepath.Join(bundle, "packs"), 0o755); err != nil {
		t.Fatal(err)
	}
	var validationErr error
	catalog, err := pack.DiscoverValidatedForDurableIntents(context.Background(), bundle, func(context.Context) error { return validationErr })
	if err != nil {
		t.Fatal(err)
	}
	rejected := errors.New("source changed since discovery")
	validationErr = rejected
	for name, observe := range map[string]func() error{
		"list":    func() error { _, err := catalog.ListCurrent(context.Background()); return err },
		"details": func() error { _, err := catalog.ListDetails(context.Background()); return err },
		"show":    func() error { _, err := catalog.Show(context.Background(), "missing"); return err },
		"observation": func() error {
			_, err := withCatalogObservation(context.Background(), newEngine(Deps{Catalog: catalog}), func(engine) (bool, error) { t.Fatal("invalid source reached the observation"); return false, nil })
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := observe(); !errors.Is(err, rejected) {
				t.Fatalf("observation error = %v", err)
			}
		})
	}
}

func TestValidatedCatalogKeepsValidationAndConsumptionInOneTransaction(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(filepath.Join(bundle, "packs"), 0o755); err != nil {
		t.Fatal(err)
	}
	assertLocked := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		guard, err := filelock.Acquire(ctx, bundle)
		if guard != nil {
			guard.Release()
			t.Fatal("source replacement acquired observation lock")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("competing transaction error = %v", err)
		}
	}
	checks := 0
	catalog, err := pack.DiscoverValidatedForDurableIntents(context.Background(), bundle, func(context.Context) error {
		checks++
		assertLocked()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = withCatalogObservation(context.Background(), newEngine(Deps{Catalog: catalog}), func(locked engine) (bool, error) {
		assertLocked()
		if locked.Catalog.ValidateSource == nil {
			t.Fatal("refresh dropped source validator")
		}
		if _, err := locked.Catalog.ListCurrent(context.Background()); err != nil {
			return false, err
		}
		assertLocked()
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checks != 2 {
		t.Fatalf("validated %d times; want once per outer observation", checks)
	}
	// The retained catalog must acquire and validate again on its next operation.
	if _, err := catalog.ListDetails(context.Background()); err != nil {
		t.Fatal(err)
	}
	if checks != 3 {
		t.Fatalf("next observation skipped validation: %d", checks)
	}
}
