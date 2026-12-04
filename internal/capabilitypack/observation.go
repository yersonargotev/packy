package capabilitypack

import "context"

// withCatalogObservation keeps catalog selection, historical resolution, and
// adapter reads on one complete catalog generation.
func withCatalogObservation[T any](ctx context.Context, f engine, observe func(engine) (T, error)) (T, error) {
	var result T
	err := f.Catalog.withCatalogLock(ctx, func(locked Catalog) error {
		fresh, err := locked.refreshed(ctx)
		if err != nil {
			return err
		}
		f.Catalog = fresh
		result, err = observe(f)
		return err
	})
	return result, err
}
