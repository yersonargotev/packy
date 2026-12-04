package lifecycle

import (
	"context"
	"reflect"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
)

func TestShowReturnsCanonicalDescriptiveResourceInventory(t *testing.T) {
	p := pack.Pack{
		ID:          "example",
		Version:     "1.0.0",
		Description: "Example Pack",
		Surfaces:    []pack.Surface{pack.SurfaceAgents},
		Resources: []pack.Resource{
			{Kind: "notice", ID: "terms", Description: "Explains the license terms."},
			{Kind: "skill", ID: "review", Description: "Reviews a change.", Requires: []string{"asset:rubric"}, Notices: []string{"notice:terms"}},
			{Kind: "asset", ID: "rubric", Description: "Provides the review rubric."},
		},
	}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}, Entries: []pack.CatalogEntry{{ID: p.ID}}}, Receipts: &fakeActivationStore{}}

	report, err := Show(context.Background(), deps, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantAuthority := "The selected or retained immutable Catalog Snapshot is the Pack content and provenance authority."
	if report.CatalogIdentity.Limitation != wantAuthority {
		t.Fatalf("catalog identity authority = %q, want %q", report.CatalogIdentity.Limitation, wantAuthority)
	}
	if report.CatalogIdentity.SchemaVersion != 1 {
		t.Fatalf("Managed Pack schema version = %d, want 1", report.CatalogIdentity.SchemaVersion)
	}
	want := []pack.DescriptiveResource{
		{
			Resource:     pack.ResourceIdentity{Kind: "asset", ID: "rubric"},
			Description:  "Provides the review rubric.",
			Role:         pack.ResourceInventoryRoleSupporting,
			Dependencies: []pack.ResourceIdentity{},
			Notices:      []pack.ResourceIdentity{},
		},
		{
			Resource:     pack.ResourceIdentity{Kind: "notice", ID: "terms"},
			Description:  "Explains the license terms.",
			Role:         pack.ResourceInventoryRoleNotice,
			Dependencies: []pack.ResourceIdentity{},
			Notices:      []pack.ResourceIdentity{},
		},
		{
			Resource:     pack.ResourceIdentity{Kind: "skill", ID: "review"},
			Description:  "Reviews a change.",
			Role:         pack.ResourceInventoryRoleOperational,
			Dependencies: []pack.ResourceIdentity{{Kind: "asset", ID: "rubric"}},
			Notices:      []pack.ResourceIdentity{{Kind: "notice", ID: "terms"}},
		},
	}
	if !reflect.DeepEqual(report.ResourceInventory, want) {
		t.Fatalf("resource inventory = %#v, want %#v", report.ResourceInventory, want)
	}
}
