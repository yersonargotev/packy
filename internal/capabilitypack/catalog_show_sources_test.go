package capabilitypack_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestShowValidatesResourceSourcesUnlessASnapshotResolverValidatedThem(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name     string
		discover func(root string) (capabilitypack.Catalog, error)
		wantErr  bool
	}{
		{"catalog root", func(root string) (capabilitypack.Catalog, error) {
			return capabilitypack.DiscoverForDurableIntents(ctx, root)
		}, true},
		{"retained Catalog Snapshot", func(root string) (capabilitypack.Catalog, error) {
			ref := capabilitypack.CatalogRef{Repository: "yersonargotev/packy-catalog", Commit: strings.Repeat("a", 40)}
			return capabilitypack.DiscoverRetainedForDurableIntents(ctx, []capabilitypack.SelectedSnapshot{{Root: root, Ref: ref}}, func(context.Context, capabilitypack.CatalogRef) (string, error) {
				return root, nil
			})
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			pack := testsupport.SkillVariants("show-sources")
			if err := pack.WriteCatalog(root); err != nil {
				t.Fatal(err)
			}
			catalog, err := test.discover(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.Show(ctx, pack.ID()); err != nil {
				t.Fatalf("Show() of an intact Pack = %v", err)
			}
			removeSkillDocuments(t, filepath.Join(root, "packs", pack.ID()))
			_, err = catalog.Show(ctx, pack.ID())
			if test.wantErr && (err == nil || !strings.Contains(err.Error(), "invalid catalog-current pack")) {
				t.Fatalf("Show() of a Pack whose skill source is missing = %v; want a source validation error", err)
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Show() after the snapshot resolver validated the snapshot = %v", err)
			}
		})
	}
}

func removeSkillDocuments(t *testing.T, root string) {
	t.Helper()
	removed := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "SKILL.md" {
			return err
		}
		removed++
		return os.Remove(path)
	})
	if err != nil || removed == 0 {
		t.Fatalf("remove skill documents below %s: removed %d, %v", root, removed, err)
	}
}
