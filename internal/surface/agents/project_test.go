package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/localprojection"
	"github.com/yersonargotev/packy/internal/pack"
)

func TestProjectInstructionCapabilityBuildsCopiedTreeAndComposableInstructions(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	source := filepath.Join(bundle, "skills", "ask-matt")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("# Ask Matt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	instructionSource := filepath.Join(bundle, "instructions", "project.md")
	if err := os.MkdirAll(filepath.Dir(instructionSource), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(instructionSource, []byte("Packy manages the selected Agents skill trees in .agents/skills.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("# Team guidance\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pack := pack.Pack{ID: "synthetic-one", Resources: []pack.Resource{{
		Kind: "skill", ID: "ask-matt", Source: "skills/ask-matt",
		Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Name: "ask-matt", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilityProjectInstruction, ProjectInstruction: &pack.ProjectInstructionCapability{ID: "project-guidance", Source: "instructions/project.md"}}}}},
	}}}
	adapter := NewSurfaceAdapter(bundle, "", "", "")
	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack, ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Projections) != 2 {
		t.Fatalf("projections = %#v", inspection.Projections)
	}
	skill := findProjectProjection(t, inspection.Projections, "skill:ask-matt")
	if skill.ID != "skill:ask-matt" || skill.Action.Kind != lifecycle.ActionAgentsProjectSkillTree || skill.Action.Source != source || skill.Action.Version != skill.DesiredFingerprint || skill.Action.Target != filepath.Join(project, ".agents", "skills", "ask-matt") {
		t.Fatalf("copied skill projection = %#v", skill)
	}
	instruction := findProjectProjection(t, inspection.Projections, "instruction:project-guidance")
	if instruction.ID != "instruction:project-guidance" || instruction.Exists || instruction.AdapterProvenance != "agents-project/v1/shared-composable-instruction/missing" || !strings.Contains(instruction.Action.Content, "# Team guidance") || !strings.Contains(instruction.Action.Content, "<!-- packy:project:instruction:project-guidance:start -->") {
		t.Fatalf("composable instruction projection = %#v", instruction)
	}
	if err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{skill.Action, instruction.Action}); err != nil {
		t.Fatal(err)
	}
	if fingerprint, err := localprojection.FingerprintExactTree(skill.Action.Target); err != nil || fingerprint != skill.DesiredFingerprint {
		t.Fatalf("copied skill fingerprint = %q, want %q: %v", fingerprint, skill.DesiredFingerprint, err)
	}
	content, err := os.ReadFile(instruction.Action.Target)
	if err != nil || string(content) != instruction.Action.Content {
		t.Fatalf("project AGENTS.md = %q, want %q: %v", content, instruction.Action.Content, err)
	}
}

func findProjectProjection(t *testing.T, projections []lifecycle.ObservedProjection, id string) lifecycle.ObservedProjection {
	t.Helper()
	for _, projection := range projections {
		if projection.ID == id {
			return projection
		}
	}
	t.Fatalf("projection %q not found in %#v", id, projections)
	return lifecycle.ObservedProjection{}
}

func TestProjectInstructionCapabilityPreservesOnlyIntactContribution(t *testing.T) {
	project := t.TempDir()
	start, end := projectInstructionMarkers("project-guidance")
	desired := start + "\nPacky manages the selected Agents skill trees in .agents/skills.\n" + end
	for _, test := range []struct {
		name, content, provenance string
		exists                    bool
		writable                  bool
	}{
		{name: "missing preserves foreign content", content: "# Team guidance\n", provenance: "missing", writable: true},
		{name: "intact preserves surrounding content", content: "# Before\n" + desired + "\n# After\n", provenance: "intact", exists: true, writable: true},
		{name: "changed intact contribution proposes receipt-gated replacement", content: strings.Replace(desired, "skill trees", "different trees", 1), provenance: "changed", exists: true, writable: true},
		{name: "orphaned marker blocks", content: start + "\n# incomplete\n", provenance: "malformed", exists: true},
		{name: "duplicate markers block", content: desired + "\n" + desired, provenance: "ambiguous", exists: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte(test.content), 0o644); err != nil {
				t.Fatal(err)
			}
			current, err := os.ReadFile(filepath.Join(project, "AGENTS.md"))
			if err != nil {
				t.Fatal(err)
			}
			projection := agentsProjectInstructionProjection(pack.ResourceIdentity{Kind: "instruction", ID: "project-guidance"}, filepath.Join(project, "AGENTS.md"), "Packy manages the selected Agents skill trees in .agents/skills.", string(current), localprojection.FingerprintBytes(current))
			if projection.Exists != test.exists || projection.AdapterProvenance != "agents-project/v1/shared-composable-instruction/"+test.provenance {
				t.Fatalf("projection = %#v", projection)
			}
			if test.writable {
				want := "# Team guidance"
				if test.provenance == "changed" {
					if projection.Action.Content != desired {
						t.Fatalf("changed intact contribution replacement = %q, want %q", projection.Action.Content, desired)
					}
				} else if test.provenance == "intact" {
					if !strings.Contains(projection.Action.Content, "# Before") || !strings.Contains(projection.Action.Content, "# After") {
						t.Fatalf("foreign surrounding content was not preserved: %q", projection.Action.Content)
					}
				} else if !strings.Contains(projection.Action.Content, want) {
					t.Fatalf("foreign surrounding content was not preserved: %q", projection.Action.Content)
				}
			}
			if !test.writable && projection.Action.Content != "" {
				t.Fatalf("blocked marker state carried write content: %q", projection.Action.Content)
			}
		})
	}
}

func TestAgentsProjectInspectionBuildsSharedComposableInstructions(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(filepath.Join(bundle, "instructions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"one.md": "First guidance\n", "two.md": "Second guidance\n"} {
		if err := os.WriteFile(filepath.Join(bundle, "instructions", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(target, []byte("# Team guidance\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	pack := pack.Pack{ID: "guide", Resources: []pack.Resource{
		{Kind: "instruction", ID: "one", Source: "instructions/one.md", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "instruction", Name: "one", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilityProjectInstruction, ProjectInstruction: &pack.ProjectInstructionCapability{ID: "one", Source: "instructions/one.md"}}}}}},
		{Kind: "instruction", ID: "two", Source: "instructions/two.md", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "instruction", Name: "two", Capabilities: []pack.SurfaceCapability{}}}},
	}}
	adapter := NewSurfaceAdapter(bundle, "", "", "")
	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack, ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Unrepresentable) != 0 || len(inspection.Projections) != 2 {
		t.Fatalf("instruction inspection = %#v", inspection)
	}
	one := findProjectProjection(t, inspection.Projections, "instruction:one")
	for _, projection := range []lifecycle.ObservedProjection{one} {
		if projection.Action.Target != target || projection.Action.Kind != lifecycle.ActionInstructionFile || !projection.Shared {
			t.Fatalf("shared instruction projection = %#v", projection)
		}
	}
	if !strings.Contains(one.Action.Content, "# Team guidance") || !strings.Contains(one.Action.Content, "First guidance") || !strings.Contains(one.Action.Content, "Second guidance") {
		t.Fatalf("composed AGENTS.md = %q", one.Action.Content)
	}
	if err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{one.Action, findProjectProjection(t, inspection.Projections, "instruction:two").Action}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != findProjectProjection(t, inspection.Projections, "instruction:two").Action.Content {
		t.Fatalf("project instructions = %q, want %q: %v", content, one.Action.Content, err)
	}
}

func TestAgentsSurfaceRefusesToWriteTheProjectPackContract(t *testing.T) {
	project := t.TempDir()
	adapter := NewSurfaceAdapter("", "", "", "")
	for kind, name := range map[lifecycle.ProjectionActionKind]string{
		lifecycle.ActionProjectManifestFile: "packy.json",
		lifecycle.ActionProjectLockFile:     "packy.lock.json",
		lifecycle.ActionProjectNoticesFile:  "PACKY-NOTICES.md",
	} {
		target := filepath.Join(project, name)
		action := lifecycle.ProjectionAction{ID: "project-contract:" + name, Kind: kind, Target: target, Content: "{}\n", FileMode: 0o644, Precondition: "missing"}
		if err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{action}); err == nil {
			t.Fatalf("Agents surface applied %s", kind)
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("Agents surface left %s after refusing it: %v", name, err)
		}
	}
}
