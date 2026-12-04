package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/platform/testprocess"
)

func TestIssue1024CatalogValidationRejectsPluginExportsThatExportRejects(t *testing.T) {
	binary := builtPackyExecutable(t)
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	claudeOnlyField := func(t *testing.T, project string) {
		t.Helper()
		writePluginFixtureFile(t, filepath.Join(project, "packs/reviewed/skills/helper/SKILL.md"), "---\nname: helper\ndescription: Reviewed helper.\ndisable-model-invocation: true\n---\nHelper content\n", 0644)
	}

	t.Run("agent-plugins contract with a Claude-only field fails validate and build", func(t *testing.T) {
		project := pluginExportProject(t, nil)
		claudeOnlyField(t, project)
		environment := testprocess.Env(t)
		out, stderr, err := runSkillAccessCLI(t, binary, t.TempDir(), environment, "catalog", "validate", "--project", project, "--json")
		if err == nil || !strings.Contains(string(out), "skill:helper") || !strings.Contains(string(out), "disable-model-invocation") {
			t.Fatalf("validate accepted a contract export rejects: %v %s %s", err, out, stderr)
		}
		assertStructuredOutput(t, repository, "catalog-validation.schema.json", string(out))
		output := filepath.Join(t.TempDir(), "unpublished")
		out, stderr, err = runSkillAccessCLI(t, binary, t.TempDir(), environment, "catalog", "build", "--project", project, "--source-repository", "yersonargotev/packy-catalog", "--source-commit", strings.Repeat("c", 40), "--out-dir", output, "--json")
		if err == nil || !strings.Contains(string(out)+stderr, "disable-model-invocation") {
			t.Fatalf("build published a contract export rejects: %v %s %s", err, out, stderr)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatal("rejected contract emitted snapshot assets")
		}
	})

	t.Run("claude-plugin contract keeps the Claude-only field valid", func(t *testing.T) {
		project := pluginExportProject(t, func(m map[string]any) {
			for _, value := range m["resources"].([]any) {
				r := value.(map[string]any)
				if r["kind"] != "skill" {
					continue
				}
				claude := pluginExportContract(r["id"].(string))
				claude["format"] = "claude-plugin"
				switch r["id"] {
				case "helper":
					r["plugin_exports"] = []any{claude}
				case "leaf":
					r["plugin_exports"] = append(r["plugin_exports"].([]any), claude)
				}
			}
		})
		claudeOnlyField(t, project)
		out, stderr, err := runSkillAccessCLI(t, binary, t.TempDir(), testprocess.Env(t), "catalog", "validate", "--project", project, "--json")
		if err != nil {
			t.Fatalf("validate rejected a legal claude-plugin contract: %v %s %s", err, out, stderr)
		}
		assertStructuredOutput(t, repository, "catalog-validation.schema.json", string(out))
	})
}
