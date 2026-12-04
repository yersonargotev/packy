package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/platform/testprocess"
)

func TestIssue980PluginExportReportsExcludedSkills(t *testing.T) {
	binary := builtPackyExecutable(t)
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	project := pluginExportProject(t, func(m map[string]any) {
		resources := m["resources"].([]any)
		for _, value := range resources {
			r := value.(map[string]any)
			if r["kind"] == "skill" && r["id"] == "guide" {
				r["plugin_exports"].([]any)[0].(map[string]any)["prerequisites"] = []string{"Bash for the generated wizard", "Git repository for the project"}
			}
		}
		skill := func(id string, requires []string, surfaces ...string) map[string]any {
			bindings := []any{}
			exclusions := []any{}
			for _, surface := range []string{"agents", "claude"} {
				if !strings.Contains(strings.Join(surfaces, ","), surface) {
					exclusions = append(exclusions, map[string]any{"surface": surface, "mode": "optional", "code": "unreviewed", "reason": "Not reviewed"})
					continue
				}
				invocation := id
				if surface == "claude" {
					invocation = "/" + id
				}
				bindings = append(bindings, map[string]any{"surface": surface, "projection": "skill", "name": id, "invocation": invocation, "mode": "native", "sharing": "exclusive", "capabilities": []any{}})
			}
			return map[string]any{"kind": "skill", "id": id, "source": "skills/" + id, "description": "Reviewed " + id, "requires": requires, "conflicts": []string{}, "notices": []string{"notice:mit"}, "bindings": bindings, "surface_exclusions": exclusions, "plugin_exports": []any{pluginExportContract(id)}}
		}
		reviewer := map[string]any{"kind": "agent", "id": "reviewer", "source": "agents/reviewer.md", "description": "Reviewed role", "mode": "subagent", "tools": []string{}, "permissions": []string{}, "requires": []string{}, "conflicts": []string{}, "notices": []string{"notice:mit"}, "bindings": []any{map[string]any{"surface": "agents", "projection": "agent", "name": "reviewer", "invocation": "reviewer", "mode": "native", "sharing": "exclusive", "capabilities": []any{}, "client_projection": map[string]any{"client": "codex", "scopes": []string{"global"}}}, map[string]any{"surface": "claude", "projection": "agent", "name": "reviewer", "invocation": "reviewer", "mode": "native", "sharing": "exclusive", "capabilities": []any{}, "client_projection": map[string]any{"client": "claude", "scopes": []string{"global", "project"}}}}, "surface_exclusions": []any{}}
		m["resources"] = append(resources, skill("blocked", []string{"skill:native-only"}, "agents", "claude"), skill("claude-only", []string{}, "claude"), skill("deep", []string{"skill:blocked", "skill:role-bound"}, "agents", "claude"), skill("role-bound", []string{"agent:reviewer"}, "agents", "claude"), reviewer)
	})
	writePluginFixtureFile(t, filepath.Join(project, "packs/reviewed/agents/reviewer.md"), "Native reviewer instructions", 0644)
	for _, id := range []string{"blocked", "claude-only", "deep", "role-bound"} {
		writePluginFixtureFile(t, filepath.Join(project, "packs/reviewed/skills", id, "SKILL.md"), "---\nname: "+id+"\ndescription: Reviewed "+id+".\n---\nBody\n", 0644)
	}
	assets := pluginExportAssets(t, project, strings.Repeat("a", 40))
	environment := testprocess.Env(t, "PATH="+t.TempDir())
	directory := t.TempDir()
	export := func(t *testing.T, args ...string) (string, error) {
		t.Helper()
		base := []string{"catalog", "candidate", "--snapshot", assets, "--workspace", filepath.Join(t.TempDir(), "candidate"), "--", "export", "reviewed", "--surface", "agents"}
		out, stderr, err := runSkillAccessCLI(t, binary, directory, environment, append(base, args...)...)
		if err != nil {
			t.Logf("stderr: %s", stderr)
		}
		return string(out), err
	}
	wantExcluded := []capabilitypack.ExcludedSkill{
		{Skill: "blocked", Reason: capabilitypack.ExclusionBlockedDependency, BlockedBy: "skill:native-only"},
		{Skill: "claude-only", Reason: capabilitypack.ExclusionNoSurfaceBinding},
		{Skill: "deep", Reason: capabilitypack.ExclusionBlockedDependency, BlockedBy: "skill:role-bound"},
		{Skill: "native-only", Reason: capabilitypack.ExclusionNotReviewedForFormat},
		{Skill: "role-bound", Reason: capabilitypack.ExclusionBlockedDependency, BlockedBy: "agent:reviewer"},
	}

	t.Run("default selection exports the exportable subset and reports exclusions in JSON", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "plugin")
		out, err := export(t, "--output", output, "--json")
		if err != nil {
			t.Fatalf("default export: %v %s", err, out)
		}
		assertStructuredOutput(t, repository, "plugin-export.schema.json", out)
		var report capabilitypack.PluginExportResult
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		if strings.Join(report.SelectedSkills, ",") != "guide,helper,leaf" {
			t.Fatalf("selected skills: %v", report.SelectedSkills)
		}
		if len(report.ExcludedSkills) != len(wantExcluded) {
			t.Fatalf("excluded skills: %+v", report.ExcludedSkills)
		}
		for i, want := range wantExcluded {
			if report.ExcludedSkills[i] != want {
				t.Fatalf("excluded skill %d = %+v, want %+v", i, report.ExcludedSkills[i], want)
			}
		}
		for _, present := range report.SelectedSkills {
			if _, err := os.Stat(filepath.Join(output, "skills", present, "SKILL.md")); err != nil {
				t.Fatalf("selected skill %s was not exported: %v", present, err)
			}
		}
		for _, absent := range []string{"blocked", "claude-only", "deep", "native-only", "role-bound"} {
			if _, err := os.Lstat(filepath.Join(output, "skills", absent)); !os.IsNotExist(err) {
				t.Fatalf("excluded skill %s was exported", absent)
			}
		}
	})

	t.Run("text output lists one item per line", func(t *testing.T) {
		out, err := export(t, "--output", filepath.Join(t.TempDir(), "plugin"))
		if err != nil {
			t.Fatalf("default export: %v %s", err, out)
		}
		for _, block := range []string{
			"Selected skills:\n  - guide\n  - helper\n  - leaf\n",
			"Excluded skills:\n  - blocked: depends on skill:native-only, which cannot be exported\n  - claude-only: no agents binding\n  - deep: depends on skill:role-bound, which cannot be exported\n  - native-only: not reviewed for agent-plugins\n  - role-bound: depends on agent:reviewer, which cannot be exported\n",
			"Declared prerequisites (not verified):\n  - Bash for the generated wizard\n  - Git repository for the project\n",
		} {
			if !strings.Contains(out, block) {
				t.Fatalf("text output lacks %q:\n%s", block, out)
			}
		}
	})

	t.Run("explicit selection computes no exclusions", func(t *testing.T) {
		out, err := export(t, "--skill", "leaf", "--output", filepath.Join(t.TempDir(), "plugin"))
		if err != nil {
			t.Fatalf("explicit export: %v %s", err, out)
		}
		for _, line := range []string{"Selected skills:\n  - leaf\n", "Excluded skills: none\n", "Declared prerequisites (not verified): none\n"} {
			if !strings.Contains(out, line) {
				t.Fatalf("text output lacks %q:\n%s", line, out)
			}
		}
		out, err = export(t, "--skill", "leaf", "--output", filepath.Join(t.TempDir(), "plugin"), "--json")
		if err != nil {
			t.Fatalf("explicit export: %v %s", err, out)
		}
		assertStructuredOutput(t, repository, "plugin-export.schema.json", out)
		var report map[string]any
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		if excluded, ok := report["excluded_skills"].([]any); !ok || len(excluded) != 0 {
			t.Fatalf("explicit selection excluded_skills = %#v", report["excluded_skills"])
		}
	})

	t.Run("explicit blocked root keeps its specific failure", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "plugin")
		out, err := export(t, "--skill", "blocked", "--output", output, "--json")
		if err == nil {
			t.Fatalf("blocked root exported: %s", out)
		}
		assertStructuredOutput(t, repository, "plugin-export.schema.json", out)
		if code := pluginExportFailureCode(t, out); code != "export_failed" || !strings.Contains(out, "required skill skill:native-only is not reviewed for agent-plugins on agents") {
			t.Fatalf("blocked root failure: %s", out)
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatal("failed export published output")
		}
	})
}

func TestIssue980PluginExportWithoutExportableRootFailsBeforeOutput(t *testing.T) {
	binary := builtPackyExecutable(t)
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	project := pluginExportProject(t, func(m map[string]any) {
		for _, value := range m["resources"].([]any) {
			if r := value.(map[string]any); r["id"] != "guide" {
				delete(r, "plugin_exports")
			}
		}
	})
	assets := pluginExportAssets(t, project, strings.Repeat("b", 40))
	output := filepath.Join(t.TempDir(), "plugin")
	out, _, err := runSkillAccessCLI(t, binary, t.TempDir(), testprocess.Env(t), "catalog", "candidate", "--snapshot", assets, "--workspace", filepath.Join(t.TempDir(), "candidate"), "--", "export", "reviewed", "--surface", "agents", "--output", output, "--json")
	if err == nil {
		t.Fatalf("export without exportable root succeeded: %s", out)
	}
	assertStructuredOutput(t, repository, "plugin-export.schema.json", string(out))
	if code := pluginExportFailureCode(t, string(out)); code != "export_failed" {
		t.Fatalf("failure code = %q: %s", code, out)
	}
	for _, exclusion := range []string{"guide: depends on skill:helper, which cannot be exported", "helper: not reviewed for agent-plugins", "leaf: not reviewed for agent-plugins", "native-only: not reviewed for agent-plugins"} {
		if !strings.Contains(string(out), exclusion) {
			t.Fatalf("failure does not list %q: %s", exclusion, out)
		}
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatal("failed export created output")
	}
}

func pluginExportFailureCode(t *testing.T, out string) string {
	t.Helper()
	var report struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("failure report: %v %s", err, out)
	}
	return report.Error.Code
}
