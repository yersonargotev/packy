package capabilitypack

import (
	"context"
	"fmt"
)

// IntentPackResolver resolves the immutable Pack contract recorded by an
// activation intent.
type IntentPackResolver func(context.Context, string, string, CatalogRef) (Pack, error)

// IntentPackResolver snapshots catalog-current contracts so adapters can
// resolve ownership while the catalog observation lock is already held. Only
// receipts that reference a different, retained snapshot require storage.
func (c Catalog) IntentPackResolver() IntentPackResolver {
	current := make(map[intentPackContract]Pack, len(c.Packs))
	for _, pack := range c.Packs {
		current[intentPackContract{pack.ID, pack.Version, pack.CatalogRef}] = ClonePack(pack)
	}
	return func(ctx context.Context, id, version string, ref CatalogRef) (Pack, error) {
		if c.Bound() && ref == (CatalogRef{}) {
			return Pack{}, UnboundReceiptError(id)
		}
		if !c.selects(ref) {
			if !c.Registers(ref.Repository) {
				return Pack{}, NewUnregisteredCatalogError(id, ref.Repository)
			}
			pack, err := c.ResolveIntentPackAt(ctx, id, version, ref)
			if err != nil {
				return Pack{}, err
			}
			if pack.ID != id || pack.Version != version || pack.CatalogRef != ref {
				return Pack{}, fmt.Errorf("capability pack %q has no exact retained ownership contract for version %q at Catalog Snapshot %s", id, version, ref.Label())
			}
			return pack, nil
		}
		pack, ok := current[intentPackContract{id, version, ref}]
		if !ok {
			return Pack{}, fmt.Errorf("capability pack %q has no exact catalog-current ownership contract for version %q at Catalog Snapshot %s", id, version, ref.Label())
		}
		return ClonePack(pack), nil
	}
}

type intentPackContract struct {
	id, version string
	ref         CatalogRef
}

func UnboundReceiptError(id string) error {
	return fmt.Errorf("capability pack %q receipt names no catalog; follow %s to reinstall it", id, CatalogAdoptionGuide)
}

func (c Catalog) resolveIntentPack(ctx context.Context, id, version string) (Pack, error) {
	return c.ResolveIntentPackAt(ctx, id, version, CatalogRef{})
}

// ResolveIntentPackAt resolves the exact immutable source recorded by an
// installed receipt, including a retained Catalog Snapshot.
func (c Catalog) ResolveIntentPackAt(ctx context.Context, id, version string, ref CatalogRef) (Pack, error) {
	if c.Bound() && ref == (CatalogRef{}) {
		return Pack{}, UnboundReceiptError(id)
	}
	if !c.selects(ref) {
		if !c.Registers(ref.Repository) {
			return Pack{}, NewUnregisteredCatalogError(id, ref.Repository)
		}
		if c.ResolveSnapshot == nil {
			return Pack{}, fmt.Errorf("capability pack %q receipt references unavailable Catalog Snapshot %s", id, ref.Label())
		}
		catalogRoot, err := c.ResolveSnapshot(ctx, ref)
		if err != nil {
			return Pack{}, fmt.Errorf("resolve Catalog Snapshot %s for capability pack %q: %w", ref.Label(), id, err)
		}
		if err := ctx.Err(); err != nil {
			return Pack{}, err
		}
		// resolveSnapshot validates the retained immutable snapshot before
		// returning its catalog root. Read those bytes directly: acquiring the
		// retained catalog lock while the current catalog lock is held would allow
		// two cross-snapshot observations to deadlock in opposite order.
		historical, err := discoverRetainedForDurableIntentsUnlocked(catalogRoot, ref, c.ResolveSnapshot)
		if err != nil {
			return Pack{}, fmt.Errorf("load retained Catalog Snapshot %s: %w", ref.Label(), err)
		}
		pack, err := historical.ShowUnlocked(id)
		if err != nil {
			return Pack{}, err
		}
		if version != "" && version != pack.Version {
			return Pack{}, fmt.Errorf("capability pack %q receipt version %s does not match retained Catalog Snapshot %s version %s", id, version, ref.Label(), pack.Version)
		}
		return pack, nil
	}
	pack, err := c.Show(ctx, id)
	if err != nil {
		return Pack{}, err
	}
	if pack.CatalogRef != ref {
		return Pack{}, fmt.Errorf("capability pack %q is not in Catalog Snapshot %s", id, ref.Label())
	}
	if version != "" && version != pack.Version {
		return Pack{}, fmt.Errorf("capability pack %q receipt targets unsupported version %s; only catalog-current version %s is available", id, version, pack.Version)
	}
	return pack, nil
}

func (c Catalog) ResolveIntentPack(ctx context.Context, id, version string) (Pack, error) {
	return c.resolveIntentPack(ctx, id, version)
}

// ResolveIntentDetailAt describes the exact immutable source recorded by an
// installed receipt, including a retained Catalog Snapshot.
func (c Catalog) ResolveIntentDetailAt(ctx context.Context, id, version string, ref CatalogRef) (CatalogDetail, error) {
	pack, err := c.ResolveIntentPackAt(ctx, id, version, ref)
	if err != nil {
		return CatalogDetail{}, err
	}
	return CatalogDetailFor(pack), nil
}

func (c Catalog) ValidateUpdateRoute(id, _, toVersion string, _ Surface) error {
	pack, err := c.CatalogMetadata(id)
	if err != nil {
		return err
	}
	if pack.Version != toVersion {
		return fmt.Errorf("capability pack %q can update only to catalog-current version %s", id, pack.Version)
	}
	return nil
}
