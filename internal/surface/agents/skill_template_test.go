package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
)

func TestSkillTemplateRendersExactGlobalAndProjectTrees(t *testing.T) {
	root := t.TempDir()
	writeAgentsTemplateSkill(t, root, "helper", "---\nname: helper\n---\nhelper\n")
	writeAgentsTemplateSkill(t, root, "consumer", "---\nname: consumer # keep\n---\nUse {{packy.skill:helper}}; keep $helper.\n")
	p := pack.ResolvePackForSurface(agentsTemplatePack(root), pack.SurfaceAgents)
	skills := filepath.Join(root, "home", "skills")
	adapter := NewSurfaceAdapter(root, skills, filepath.Join(root, "home", "AGENTS.md"), "")

	inspection, err := adapter.inspectDesired(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	consumer := agentsProjection(t, inspection, "skill:fixture-consumer")
	assertAgentsRenderedTree(t, consumer.Action, "fixture-consumer", "fixture-helper")
	if consumer.Action.Kind != lifecycle.ActionSkillTree || consumer.Action.Source != "" {
		t.Fatalf("global template action = %+v", consumer.Action)
	}
	if applyErr := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{inspection.Projections[0].Action, inspection.Projections[1].Action}); applyErr != nil {
		t.Fatal(applyErr)
	}
	converged, err := adapter.inspectDesired(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, projection := range converged.Projections {
		if projection.ObservedFingerprint != projection.DesiredFingerprint {
			t.Fatalf("global template did not converge: %+v", projection)
		}
	}

	project, err := adapter.inspectProject(context.Background(), p, filepath.Join(root, "project"))
	if err != nil {
		t.Fatal(err)
	}
	projectConsumer := agentsProjection(t, project, "skill:consumer")
	assertAgentsRenderedTree(t, projectConsumer.Action, "fixture-consumer", "fixture-helper")
	if projectConsumer.Action.Kind != lifecycle.ActionAgentsProjectSkillTree || projectConsumer.Action.FileMode != 0o755 {
		t.Fatalf("project template action = %+v", projectConsumer.Action)
	}

	removal, err := adapter.inspectPriorTransition(context.Background(), p, pack.Pack{ID: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	removed := agentsProjection(t, removal, "skill:fixture-consumer")
	if removed.Action.Kind != lifecycle.ActionSkillTree || removed.Action.Mode != lifecycle.ProjectionDeleteTarget {
		t.Fatalf("template removal = %+v", removed.Action)
	}
}

func agentsTemplatePack(root string) pack.Pack {
	capability := pack.SurfaceCapability{Type: pack.SurfaceCapabilitySkillTemplate, SkillTemplate: &pack.SkillTemplateCapability{Naming: pack.SkillTemplateNamingPack}}
	return pack.Pack{ID: "fixture", Resources: []pack.Resource{
		{Kind: "skill", ID: "helper", Source: "helper", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "helper", Capabilities: []pack.SurfaceCapability{capability}}}},
		{Kind: "skill", ID: "consumer", Source: "consumer", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: "consumer", Capabilities: []pack.SurfaceCapability{capability}}}},
	}}
}

func writeAgentsTemplateSkill(t *testing.T, root, name, content string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func agentsProjection(t *testing.T, inspection lifecycle.SurfaceInspection, id string) lifecycle.ObservedProjection {
	t.Helper()
	for _, projection := range inspection.Projections {
		if projection.ID == id {
			return projection
		}
	}
	t.Fatalf("projection %q missing: %+v", id, inspection.Projections)
	return lifecycle.ObservedProjection{}
}

func assertAgentsRenderedTree(t *testing.T, action lifecycle.ProjectionAction, self, reference string) {
	t.Helper()
	for _, file := range action.TreeFiles {
		if file.Path == "SKILL.md" {
			body := string(file.Content)
			if !strings.Contains(body, "name: "+self+" # keep") || !strings.Contains(body, "Use "+reference+"; keep $helper.") {
				t.Fatalf("rendered SKILL.md = %q", body)
			}
			return
		}
	}
	t.Fatal("rendered action has no SKILL.md")
}
