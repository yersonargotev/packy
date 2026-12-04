package lifecycle

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestSkillTemplateCapabilitySupportsSkillBindingsOnEverySurface(t *testing.T) {
	for _, surface := range pack.SupportedSurfaces() {
		t.Run(string(surface), func(t *testing.T) {
			binding := pack.Binding{
				Surface: surface, Projection: "skill", Name: "guide", Invocation: pack.NativeSkillInvocation(surface, "guide"),
				Mode: "native", Sharing: "exclusive", Capabilities: []pack.SurfaceCapability{{
					Type:          pack.SurfaceCapabilitySkillTemplate,
					SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack},
				}},
			}
			resource := pack.Resource{Kind: "skill", ID: "guide", Bindings: []pack.Binding{binding}}
			if err := pack.ValidateBindingV3(resource, binding, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSkillTemplateCapabilityRejectsInvalidOrForeignData(t *testing.T) {
	valid := pack.Binding{
		Surface: pack.SurfaceAgents, Projection: "skill", Name: "guide", Invocation: "guide",
		Mode: "native", Sharing: "exclusive", Capabilities: []pack.SurfaceCapability{{
			Type:          pack.SurfaceCapabilitySkillTemplate,
			SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingNative},
		}},
	}
	tests := []struct {
		name string
		edit func(*pack.Resource, *pack.Binding)
		want string
	}{
		{"non-skill", func(r *pack.Resource, _ *pack.Binding) { r.Kind = "command" }, "requires a skill binding"},
		{"non-skill projection", func(_ *pack.Resource, b *pack.Binding) { b.Projection = "instruction" }, "requires a skill binding"},
		{"noncanonical invocation", func(_ *pack.Resource, b *pack.Binding) { b.Invocation = "run guide" }, "canonical native skill invocation"},
		{"missing data", func(_ *pack.Resource, b *pack.Binding) { b.Capabilities[0].SkillTemplate = nil }, "requires skill_template data"},
		{"invalid naming", func(_ *pack.Resource, b *pack.Binding) { b.Capabilities[0].SkillTemplate.Naming = "custom" }, "naming must be native or pack"},
		{"foreign data", func(_ *pack.Resource, b *pack.Binding) {
			b.Capabilities[0].ProjectInstruction = &pack.ProjectInstructionCapability{ID: "x", Source: "instructions/x.md"}
		}, "does not accept other capability data"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			binding := pack.ClonePack(pack.Pack{Resources: []pack.Resource{{Bindings: []pack.Binding{valid}}}}).Resources[0].Bindings[0]
			resource := pack.Resource{Kind: "skill", ID: "guide", Bindings: []pack.Binding{binding}}
			test.edit(&resource, &binding)
			resource.Bindings[0] = binding
			err := pack.ValidateBindingV3(resource, binding, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestResolvePackForSurfaceAppliesTemplateNamingOnceBeforeAliases(t *testing.T) {
	p := pack.Pack{ID: "pstack", Resources: []pack.Resource{{
		Kind: "skill", ID: "tdd", Bindings: []pack.Binding{{
			Surface: pack.SurfaceAgents, Projection: "skill", Name: "tdd", Invocation: "tdd", Capabilities: []pack.SurfaceCapability{{
				Type:          pack.SurfaceCapabilitySkillTemplate,
				SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack},
			}},
		}},
	}}}

	resolved := pack.ResolvePackForSurface(p, pack.SurfaceAgents)
	resolvedAgain := pack.ResolvePackForSurface(resolved, pack.SurfaceAgents)
	if got, want := resolvedAgain.Resources[0].Bindings[0].Name, "pstack-tdd"; got != want {
		t.Fatalf("resolved name = %q, want %q", got, want)
	}
	if got, want := resolvedAgain.Resources[0].Bindings[0].Invocation, "pstack-tdd"; got != want {
		t.Fatalf("resolved invocation = %q, want %q", got, want)
	}
	aliased := ResourceWithSurfaceAlias(resolvedAgain.Resources[0], []receipt.SurfaceAlias{{Kind: "skill", ID: "tdd", Name: "red-green"}}, pack.SurfaceAgents)
	if got := aliased.Bindings[0].Name; got != "red-green" {
		t.Fatalf("aliased name = %q", got)
	}
	if got := aliased.Bindings[0].Invocation; got != "red-green" {
		t.Fatalf("aliased invocation = %q", got)
	}
	if got := p.Resources[0].Bindings[0].Name; got != "tdd" {
		t.Fatalf("canonical pack was mutated: %q", got)
	}
}

func TestSkillTemplateNamesIncludesEffectiveOrdinarySkillDependencies(t *testing.T) {
	p := pack.Pack{ID: "pstack", Resources: []pack.Resource{
		{Kind: "skill", ID: "helper", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "helper"}}},
		{Kind: "skill", ID: "tdd", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "tdd", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack}}}}}}}}
	want := map[string]string{"helper": "helper", "tdd": "pstack-tdd"}
	if got := pack.SkillTemplateNames(pack.ResolvePackForSurface(p, pack.SurfaceClaude), pack.SurfaceClaude); !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %#v, want %#v", got, want)
	}
}

func TestSkillTemplateNamingPreservesHostInvocationSyntax(t *testing.T) {
	for _, surface := range pack.SupportedSurfaces() {
		t.Run(string(surface), func(t *testing.T) {
			p := pack.Pack{ID: "pstack", Resources: []pack.Resource{{
				Kind: "skill", ID: "tdd", Bindings: []pack.Binding{{
					Surface: surface, Projection: "skill", Name: "tdd", Invocation: pack.NativeSkillInvocation(surface, "tdd"),
					Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack}}},
				}},
			}}}
			resolved := pack.ResolvePackForSurface(p, surface)
			binding := resolved.Resources[0].Bindings[0]
			if got, want := binding.Invocation, pack.NativeSkillInvocation(surface, "pstack-tdd"); got != want {
				t.Fatalf("resolved invocation = %q, want %q", got, want)
			}
		})
	}
}

func TestSkillTemplateLifecycleMetadataUsesEffectiveNamesAndAliases(t *testing.T) {
	for _, surface := range pack.SupportedSurfaces() {
		t.Run(string(surface), func(t *testing.T) {
			p := pack.Pack{ID: "pstack", Surfaces: []pack.Surface{surface}, Resources: []pack.Resource{{
				Kind: "skill", ID: "tdd", Bindings: []pack.Binding{{
					Surface: surface, Projection: "skill", Name: "tdd", Invocation: pack.NativeSkillInvocation(surface, "tdd"),
					Mode: "native", Sharing: "exclusive", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack}}},
				}},
			}}}
			contract := LifecycleContractFor(p, surface, nil)
			wantName := "pstack-tdd"
			if len(contract.Bindings) != 1 || contract.Bindings[0].Name != wantName || contract.Bindings[0].Invocation != pack.NativeSkillInvocation(surface, wantName) {
				t.Fatalf("resolved lifecycle binding = %#v", contract.Bindings)
			}
			aliased := LifecycleContractFor(p, surface, []receipt.SurfaceAlias{{Kind: "skill", ID: "tdd", Name: "red-green"}})
			if len(aliased.Bindings) != 1 || aliased.Bindings[0].Name != "red-green" || aliased.Bindings[0].Invocation != pack.NativeSkillInvocation(surface, "red-green") {
				t.Fatalf("aliased lifecycle binding = %#v", aliased.Bindings)
			}
		})
	}
}

func TestSkillTemplateGeneratedNameHasPortableLimit(t *testing.T) {
	for _, length := range []int{58, 59} {
		p := pack.Pack{ID: strings.Repeat("a", length), Resources: []pack.Resource{{
			Kind: "skill", ID: "guide", Bindings: []pack.Binding{{
				Surface: pack.SurfaceClaude, Projection: "skill", Name: "guide", Capabilities: []pack.SurfaceCapability{{
					Type:          pack.SurfaceCapabilitySkillTemplate,
					SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack},
				}},
			}},
		}}}
		err := pack.ValidateSkillTemplateNames(p)
		if length == 58 && err != nil {
			t.Fatalf("64-character generated name was rejected: %v", err)
		}
		if length == 59 && (err == nil || !strings.Contains(err.Error(), "exceeds 64 characters")) {
			t.Fatalf("65-character generated name error = %v", err)
		}
	}
}

func TestClonePackCopiesSkillTemplateCapability(t *testing.T) {
	p := pack.Pack{Resources: []pack.Resource{{Bindings: []pack.Binding{{Capabilities: []pack.SurfaceCapability{{
		Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingNative},
	}}}}}}}
	cloned := pack.ClonePack(p)
	cloned.Resources[0].Bindings[0].Capabilities[0].SkillTemplate.Naming = pack.SkillTemplateNamingPack
	if got := p.Resources[0].Bindings[0].Capabilities[0].SkillTemplate.Naming; got != pack.SkillTemplateNamingNative {
		t.Fatalf("clone mutated source capability: %q", got)
	}
}

func TestValidateSkillTemplateSourcesAcceptsReviewedDirectReferencesWithoutMutatingSource(t *testing.T) {
	root := t.TempDir()
	tddBody := "---\nname: tdd\n---\nUse ${{packy.skill:teach}} or /{{packy.skill:tdd}}.\n"
	writeSkillTemplateFixture(t, root, "skills/tdd", tddBody)
	writeSkillTemplateFixture(t, root, "skills/teach", "---\nname: teach\n---\nTeach.\n")
	p := skillTemplateValidationPack(root, []string{"skill:teach"})

	if err := pack.ValidateSkillTemplateSources(p, root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "skills/tdd/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != tddBody {
		t.Fatalf("validation mutated source: %q", data)
	}
}

func TestValidateSkillTemplateSourcesRejectsUnsafeReferenceContracts(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		requires  []string
		configure func(*pack.Pack)
		want      string
	}{
		{
			name: "directive without capability", body: "---\nname: tdd\n---\n{{packy.skill:teach}}\n", requires: []string{"skill:teach"},
			configure: func(p *pack.Pack) { p.Resources[0].Bindings[0].Capabilities = []pack.SurfaceCapability{} },
			want:      `without the "skill-template" capability`,
		},
		{
			name: "malformed directive", body: "---\nname: tdd\n---\n{{packy.skill:Teach}}\n", requires: []string{"skill:teach"},
			want: "invalid logical ID",
		},
		{
			name: "invalid frontmatter", body: "---\ndescription: missing name\n---\nBody.\n", requires: []string{"skill:teach"},
			want: "missing a name scalar",
		},
		{
			name: "missing direct dependency", body: "---\nname: tdd\n---\n{{packy.skill:teach}}\n", requires: []string{},
			want: "without a direct requires dependency",
		},
		{
			name: "target excluded", body: "---\nname: tdd\n---\n{{packy.skill:teach}}\n", requires: []string{"skill:teach"},
			configure: func(p *pack.Pack) {
				p.Resources[1].Bindings = nil
				p.Resources[1].SurfaceExclusions = []pack.SurfaceExclusion{{Surface: pack.SurfaceAgents, Mode: "mandatory", Code: "unsupported", Reason: "Unavailable"}}
			},
			want: "absent, excluded, or unbound skill",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeSkillTemplateFixture(t, root, "skills/tdd", test.body)
			writeSkillTemplateFixture(t, root, "skills/teach", "---\nname: teach\n---\nTeach.\n")
			p := skillTemplateValidationPack(root, test.requires)
			if test.configure != nil {
				test.configure(&p)
			}
			err := pack.ValidateSkillTemplateSources(p, root)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestValidateSkillTemplateSourcesUsesEffectiveVariantOnly(t *testing.T) {
	root := t.TempDir()
	writeSkillTemplateFixture(t, root, "skills/tdd", "---\nname: tdd\n---\n{{packy.skill:Not-Valid}}\n")
	writeSkillTemplateFixture(t, root, "skills/tdd-agents", "---\nname: tdd\n---\nAgents body.\n")
	writeSkillTemplateFixture(t, root, "skills/teach", "---\nname: teach\n---\nTeach.\n")
	p := skillTemplateValidationPack(root, []string{"skill:teach"})
	variantSource := "skills/tdd-agents"
	p.Resources[0].Variants = pack.ResourceVariants{{Surface: pack.SurfaceAgents, Source: &variantSource}}

	if err := pack.ValidateSkillTemplateSources(p, root); err != nil {
		t.Fatalf("effective variant validation: %v", err)
	}
}

func skillTemplateValidationPack(root string, requires []string) pack.Pack {
	return pack.Pack{ID: "pstack", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{
			Kind: "skill", ID: "tdd", Source: "skills/tdd", Requires: requires, CatalogRoot: root,
			Bindings: []pack.Binding{{
				Surface: pack.SurfaceAgents, Projection: "skill", Name: "tdd", Capabilities: []pack.SurfaceCapability{{
					Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack},
				}},
			}},
		},
		{
			Kind: "skill", ID: "teach", Source: "skills/teach", CatalogRoot: root,
			Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "teach", Capabilities: []pack.SurfaceCapability{}}},
		},
	}}
}

func writeSkillTemplateFixture(t *testing.T, root, source, body string) {
	t.Helper()
	directory := filepath.Join(root, filepath.FromSlash(source))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHydrateProjectLockPreservesReceiptedEffectiveSkillName(t *testing.T) {
	lock, err := hydrateProjectLock(ProjectLockProposal{
		SchemaVersion: 1,
		Receipts: []receipt.InstalledPackReceipt{{
			Pack: receipt.InstalledPackIdentity{ID: "pstack", Version: "1.0.0"}, Surface: pack.SurfaceAgents,
			ReadinessObligations: []pack.ReadinessObligation{}, ExternalRequirements: []string{},
			Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{},
			Resources:   []pack.ResourceIdentity{{Kind: "skill", ID: "tdd"}},
			Projections: []receipt.InstalledProjection{{ID: "skill:tdd", Target: ".agents/skills/pstack-tdd", Digest: strings.Repeat("a", 64), FileMode: 0o755}},
			Sensitive:   []receipt.ProjectSensitiveDisclosure{},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Bindings) != 1 || lock.Bindings[0].Name != "pstack-tdd" || lock.Bindings[0].Invocation != "pstack-tdd" {
		t.Fatalf("hydrated bindings = %#v", lock.Bindings)
	}
}
