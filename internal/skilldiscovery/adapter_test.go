package skilldiscovery

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
)

func putSkill(t *testing.T, root, name, body string) {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: fixture\n---\n"+body), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "helper.txt"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSameSurfaceDiscoveryComparesCompleteTrees(t *testing.T) {
	for _, surface := range []capabilitypack.Surface{capabilitypack.SurfaceAgents, capabilitypack.SurfaceClaude} {
		t.Run(string(surface), func(t *testing.T) {
			root := t.TempDir()
			nativeRoot := filepath.Join(root, "native/skills")
			source := filepath.Join(root, "source")
			putSkill(t, source, "guide", "desired")
			target := filepath.Join(nativeRoot, "guide")
			existing := filepath.Join(nativeRoot, "another-directory")
			putSkill(t, existing, "guide", "installed")
			observer := Observer{Surface: surface, GlobalRoots: map[capabilitypack.Surface]string{surface: nativeRoot}}
			observation := capabilitypack.SurfaceInspection{Projections: []capabilitypack.ObservedProjection{{ID: "skill:guide", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: source, Target: target}}}}
			facts, err := observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, observation)
			if err != nil || len(facts) != 1 || facts[0].Fingerprint == facts[0].OtherFingerprint {
				t.Fatalf("divergent facts=%+v err=%v", facts, err)
			}
			putSkill(t, existing, "guide", "desired")
			facts, err = observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, observation)
			if err != nil || len(facts) != 1 || facts[0].Fingerprint != facts[0].OtherFingerprint {
				t.Fatalf("equal facts=%+v err=%v", facts, err)
			}
			if err := os.WriteFile(filepath.Join(existing, "helper.txt"), []byte("changed auxiliary"), 0644); err != nil {
				t.Fatal(err)
			}
			facts, err = observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, observation)
			if err != nil || len(facts) != 1 || facts[0].Fingerprint == facts[0].OtherFingerprint {
				t.Fatalf("auxiliary facts=%+v err=%v", facts, err)
			}
			putSkill(t, existing, "guide", "desired")
			if err := os.Chmod(filepath.Join(existing, "helper.txt"), 0700); err != nil {
				t.Fatal(err)
			}
			facts, err = observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, observation)
			if err != nil || len(facts) != 1 || facts[0].Fingerprint == facts[0].OtherFingerprint {
				t.Fatalf("executable mode facts=%+v err=%v", facts, err)
			}
		})
	}
}

func TestDiscoveryIgnoresOtherSurfacesAndRetiredRoots(t *testing.T) {
	for _, surface := range []capabilitypack.Surface{capabilitypack.SurfaceAgents, capabilitypack.SurfaceClaude} {
		t.Run(string(surface), func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			roots := map[capabilitypack.Surface]string{
				capabilitypack.SurfaceAgents:       filepath.Join(root, "home/.agents/skills"),
				capabilitypack.SurfaceClaude:       filepath.Join(root, "home/.claude/skills"),
				capabilitypack.Surface("opencode"): filepath.Join(root, "config/opencode/skills"),
			}
			other := capabilitypack.SurfaceAgents
			if surface == other {
				other = capabilitypack.SurfaceClaude
			}
			putSkill(t, filepath.Join(roots[other], "guide"), "guide", "other surface")
			putSkill(t, filepath.Join(roots[capabilitypack.Surface("opencode")], "guide"), "guide", "retired global")
			for _, path := range []string{".opencode/skills/guide", ".opencode/skill/guide"} {
				putSkill(t, filepath.Join(project, path), "guide", "retired project")
			}
			source := filepath.Join(root, "source")
			putSkill(t, source, "guide", "desired")
			observer := Observer{Surface: surface, GlobalRoots: roots, WorkingDirectory: project}
			inspection := capabilitypack.SurfaceInspection{Projections: []capabilitypack.ObservedProjection{{ID: "skill:guide", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: source, Target: filepath.Join(roots[surface], "guide")}}}}
			facts, err := observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, inspection)
			if err != nil || len(facts) != 0 {
				t.Fatalf("foreign roots discovered: %+v %v", facts, err)
			}
		})
	}
}

func TestDiscoveryUsesFrontmatterAndStopsAtWorktreeBoundary(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	nested := filepath.Join(project, "src")
	for _, dir := range []string{filepath.Join(project, ".git"), nested} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(root, "source")
	putSkill(t, source, "guide", "desired")
	outside := filepath.Join(root, ".agents/skills/guide")
	putSkill(t, outside, "guide", "outside")
	observer := Observer{Surface: capabilitypack.SurfaceAgents, WorkingDirectory: nested}
	inspection := capabilitypack.SurfaceInspection{Projections: []capabilitypack.ObservedProjection{{ID: "skill:guide", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: source, Target: filepath.Join(root, "home/.agents/skills/renamed")}}}}
	facts, err := observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, inspection)
	if err != nil || len(facts) != 0 {
		t.Fatalf("escaped worktree: %+v %v", facts, err)
	}
	foreign := filepath.Join(project, ".agents/skills/another-directory")
	putSkill(t, foreign, "guide", "foreign")
	if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("---\ndescription: 'literal --- delimiter'\nname: guide\n---\nforeign\n"), 0644); err != nil {
		t.Fatal(err)
	}
	facts, err = observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, inspection)
	if err != nil || len(facts) != 1 || facts[0].OtherTarget != foreign {
		t.Fatalf("native frontmatter collision missed: %+v %v", facts, err)
	}
}

func TestDesiredSameNameTreesCannotHideBehindDifferentTargets(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "source-a"), filepath.Join(root, "source-b")
	putSkill(t, a, "same", "one")
	putSkill(t, b, "same", "two")
	observer := Observer{Surface: capabilitypack.SurfaceAgents}
	facts, err := observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, capabilitypack.SurfaceInspection{Projections: []capabilitypack.ObservedProjection{
		{ID: "skill:one", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: a, Target: filepath.Join(root, "skills/one")}},
		{ID: "skill:two", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: b, Target: filepath.Join(root, "skills/two")}},
	}})
	if err != nil || len(facts) != 1 || facts[0].Fingerprint == facts[0].OtherFingerprint {
		t.Fatalf("same-name desired trees: %+v %v", facts, err)
	}
}

func TestDiscoveryReflectsSkillsAddedAndRemovedBetweenObservations(t *testing.T) {
	root := t.TempDir()
	nativeRoot := filepath.Join(root, "native/skills")
	source := filepath.Join(root, "source")
	putSkill(t, source, "guide", "desired")
	putSkill(t, filepath.Join(nativeRoot, "unrelated"), "unrelated", "other")
	observer := Observer{Surface: capabilitypack.SurfaceAgents, GlobalRoots: map[capabilitypack.Surface]string{capabilitypack.SurfaceAgents: nativeRoot}}
	inspection := capabilitypack.SurfaceInspection{Projections: []capabilitypack.ObservedProjection{{ID: "skill:guide", Goal: capabilitypack.ProjectionPresent, Action: capabilitypack.ProjectionAction{Source: source, Target: filepath.Join(nativeRoot, "guide")}}}}
	observe := func() []capabilitypack.SkillDiscoveryFact {
		t.Helper()
		facts, err := observer.Observe(context.Background(), capabilitypack.SurfaceTransition{}, inspection)
		if err != nil {
			t.Fatal(err)
		}
		return facts
	}
	if facts := observe(); len(facts) != 0 {
		t.Fatalf("facts before add = %+v", facts)
	}
	added := filepath.Join(nativeRoot, "copy")
	putSkill(t, added, "guide", "desired")
	if facts := observe(); len(facts) != 1 || facts[0].OtherTarget != added || facts[0].Fingerprint != facts[0].OtherFingerprint {
		t.Fatalf("facts after add = %+v", facts)
	}
	if err := os.RemoveAll(added); err != nil {
		t.Fatal(err)
	}
	if facts := observe(); len(facts) != 0 {
		t.Fatalf("facts after remove = %+v", facts)
	}
}
