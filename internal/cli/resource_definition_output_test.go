package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
)

func TestSelectedDefinitionExplanationIsSharedAcrossPresentations(t *testing.T) {
	variantSource := "skills/agents/guide"
	p := pack.Pack{ID: "definitions", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude}, Resources: []pack.Resource{{
		Kind: "skill", ID: "guide", Description: "Reviewed guide", Source: "skills/common/guide",
		Origin:   &pack.ResourceOrigin{ID: "upstream", Path: "guide", Relationship: "exact-copy"},
		Notices:  []string{"notice:mit"},
		Bindings: []pack.Binding{{Surface: pack.SurfaceAgents}, {Surface: pack.SurfaceClaude}},
		Variants: []pack.ResourceVariant{{Surface: pack.SurfaceAgents, Source: &variantSource, Origin: &pack.ResourceOrigin{ID: "upstream", Path: "guide", Relationship: "adapted"}}},
	}}}
	for _, surface := range p.Surfaces {
		contract := lifecycle.LifecycleContractFor(p, surface, nil)
		if len(contract.ResourceDefinitions) != 1 {
			t.Fatalf("definitions = %#v", contract.ResourceDefinitions)
		}
		definition := contract.ResourceDefinitions[0]
		wantKind, wantSource, wantRelationship := "common", "skills/common/guide", "exact-copy"
		if surface == pack.SurfaceAgents {
			wantKind, wantSource, wantRelationship = "surface_variant", variantSource, "adapted"
		}
		if definition.Definition != wantKind || definition.Source != wantSource || definition.Origin.Relationship != wantRelationship || len(definition.Notices) != 1 {
			t.Fatalf("selected definition = %#v", definition)
		}
		var human bytes.Buffer
		if err := renderPackShowContract(&human, contract); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(human.String(), definition.Summary()) {
			t.Fatalf("human output omits selected body: %s", human.String())
		}
		preview := globalPreviewForTUI(lifecyclePreviewReport{Contract: contract})
		if !reflect.DeepEqual(preview.ResourceDefinitions, []string{definition.Summary()}) {
			t.Fatalf("TUI definitions = %#v", preview.ResourceDefinitions)
		}
		definitions := pack.ResourceDefinitionsFor(p, surface)
		definitions[0].Origin.Relationship = "modified"
	}
	if p.Resources[0].Source != "skills/common/guide" || p.Resources[0].Origin.Relationship != "exact-copy" || p.Resources[0].Variants[0].Origin.Relationship != "adapted" {
		t.Fatal("presentation mutated retained catalog")
	}
}
