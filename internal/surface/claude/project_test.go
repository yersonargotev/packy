package claude

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestClaudeProjectUsesDeclaredCompositeSkillCapability(t *testing.T) {
	bundle, pack := claudeCompositeFixture(t)
	pack.ID = "synthetic-project"
	project := t.TempDir()
	adapter := NewSurfaceAdapter(bundle, NewCanonicalLayout(""), "", "", nil, nil)

	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: pack, ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	composite, err := claudeCompositeSkill(pack, pack.Resources[0], pack.Resources[0].Bindings[0], bundle)
	if err != nil {
		t.Fatal(err)
	}
	projectFingerprint, err := fingerprintCompositeFiles(composite.Files, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	var action lifecycle.ProjectionAction
	for _, projection := range inspection.Projections {
		if projection.ID == "skill:example" {
			if projection.DesiredFingerprint != projectFingerprint || projection.Action.FileMode != 0o755 {
				t.Fatalf("project fingerprint = %q, mode = %o, want %q and 0755", projection.DesiredFingerprint, projection.Action.FileMode, projectFingerprint)
			}
			action = projection.Action
		}
	}
	if action.ID == "" {
		t.Fatal("composite skill projection missing")
	}
	action.PreviewOnly = false
	if err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{action}); err != nil {
		t.Fatal(err)
	}
	for _, file := range composite.Files {
		got, err := os.ReadFile(filepath.Join(action.Target, filepath.FromSlash(file.Path)))
		if err != nil || !bytes.Equal(got, file.Content) {
			t.Fatalf("project composite file %s = %q, err=%v", file.Path, got, err)
		}
	}
}

func TestClaudeProjectAdapterPreservesInstructionsAndForeignConfiguration(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(bundle, "instructions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "instructions", "memory.md"), []byte("Use durable memory.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "assets", "checklist.md"), []byte("# Checklist\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "CLAUDE.md"), []byte("# Team instructions\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".mcp.json"), []byte("{\n  \"foreign\": true\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := pack.Pack{ID: "portable", Resources: []pack.Resource{
		{Kind: "instruction", ID: "memory", Source: "instructions/memory.md", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "instruction", Name: "memory"}}},
		{Kind: "asset", ID: "checklist", Source: "assets/checklist.md"},
	}}
	adapter := NewSurfaceAdapter(bundle, NewCanonicalLayout(""), "", "", nil, nil)
	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: p, ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	actions := make([]lifecycle.ProjectionAction, len(inspection.Projections))
	for i := range inspection.Projections {
		actions[i] = inspection.Projections[i].Action
		actions[i].PreviewOnly = false
	}
	if actionErr := adapter.ApplyProjections(context.Background(), actions); actionErr != nil {
		t.Fatal(actionErr)
	}
	instructions, err := os.ReadFile(filepath.Join(project, "CLAUDE.md"))
	if err != nil || !strings.Contains(string(instructions), "# Team instructions") || !strings.Contains(string(instructions), "pack:portable:memory") {
		t.Fatalf("instructions = %q, err=%v", instructions, err)
	}
	mcpBytes, err := os.ReadFile(filepath.Join(project, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(mcpBytes) != "{\n  \"foreign\": true\n}\n" {
		t.Fatalf("foreign config changed: %q", mcpBytes)
	}
	lock := lifecycle.ProjectLockProposal{Bindings: []receipt.LifecycleBinding{
		{Kind: "instruction", ID: "memory", Projection: "instruction", Name: "memory"},
	}}
	for _, projection := range inspection.Projections {
		relative, relErr := filepath.Rel(project, projection.Action.Target)
		if relErr != nil {
			t.Fatal(relErr)
		}
		lock.Projections = append(lock.Projections, lifecycle.ProjectProjectionPlan{
			Resource: pack.ResourceIdentity{Kind: strings.SplitN(projection.ID, ":", 2)[0], ID: strings.SplitN(projection.ID, ":", 2)[1]},
			Target:   filepath.ToSlash(relative), DesiredFingerprint: projection.DesiredFingerprint, Command: projection.Action.Command, Args: projection.Action.Args,
			OwnerPack: "portable", Surface: pack.SurfaceClaude,
		})
	}
	installation := lifecycle.ProjectInstallation{Manifest: lifecycle.ProjectContractProposal{Packs: []lifecycle.ProjectManifestPack{{ID: "portable", Surfaces: []pack.Surface{pack.SurfaceClaude}}}}, Lock: lock}
	tampered := installation
	tampered.Lock.Projections = append([]lifecycle.ProjectProjectionPlan(nil), lock.Projections...)
	for i := range tampered.Lock.Projections {
		if tampered.Lock.Projections[i].Resource.Kind == "asset" {
			tampered.Lock.Projections[i].Target = ".claude/other/checklist.md"
		}
	}
	if _, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ProjectRoot: project, ProjectInstallation: &tampered}); err == nil {
		t.Fatal("Claude locked inspection trusted a tampered asset target")
	}
	removal, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ProjectRoot: project, ProjectInstallation: &installation, ProjectGoal: lifecycle.ProjectionAbsent})
	if err != nil {
		t.Fatal(err)
	}
	removeActions := make([]lifecycle.ProjectionAction, len(removal.Projections))
	for i := range removal.Projections {
		removeActions[i] = removal.Projections[i].Action
	}
	if actionErr := adapter.ApplyProjections(context.Background(), removeActions); actionErr != nil {
		t.Fatal(actionErr)
	}
	instructions, err = os.ReadFile(filepath.Join(project, "CLAUDE.md"))
	if err != nil || string(instructions) != "# Team instructions\n" {
		t.Fatalf("removed instructions = %q, err=%v", instructions, err)
	}
	mcpBytes, err = os.ReadFile(filepath.Join(project, ".mcp.json"))
	if err != nil || string(mcpBytes) != "{\n  \"foreign\": true\n}\n" {
		t.Fatalf("foreign config changed: %q, %v", mcpBytes, err)
	}

}

func TestClaudeSurfaceRefusesToWriteTheProjectPackContract(t *testing.T) {
	project := t.TempDir()
	adapter := NewSurfaceAdapter("", NewCanonicalLayout(""), "", "", nil, nil)
	for kind, name := range map[lifecycle.ProjectionActionKind]string{
		lifecycle.ActionProjectManifestFile: "packy.json",
		lifecycle.ActionProjectLockFile:     "packy.lock.json",
		lifecycle.ActionProjectNoticesFile:  "PACKY-NOTICES.md",
	} {
		target := filepath.Join(project, name)
		action := lifecycle.ProjectionAction{ID: "project-contract:" + name, Kind: kind, Target: target, Content: "{}\n", FileMode: 0o644, Precondition: "missing"}
		if err := adapter.ApplyProjections(context.Background(), []lifecycle.ProjectionAction{action}); err == nil {
			t.Fatalf("Claude surface applied %s", kind)
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("Claude surface left %s after refusing it: %v", name, err)
		}
	}
}
