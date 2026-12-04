package lifecycle

import (
	"context"

	"github.com/yersonargotev/packy/internal/pack"
)

// withCatalogObservation keeps catalog selection, historical resolution, and
// adapter reads on one complete catalog generation.
func withCatalogObservation[T any](ctx context.Context, f engine, observe func(engine) (T, error)) (T, error) {
	var result T
	err := f.Catalog.WithCatalogLock(ctx, func(locked pack.Catalog) error {
		fresh, err := locked.Refreshed(ctx)
		if err != nil {
			return err
		}
		f.Catalog = fresh
		result, err = observe(f)
		return err
	})
	return result, err
}
