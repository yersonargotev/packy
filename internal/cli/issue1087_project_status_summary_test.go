package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue1087HealthyProjectStatusOfEveryPackShowsNoCondition(t *testing.T) {
	pack := testsupport.SkillVariantDependencies("healthy")
	opts, _ := installIssue1055Project(t, pack)
	out, err := executeCommand(t, NewRootCommand(opts), "status", "--project")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if !strings.HasPrefix(out, pack.ID()+" "+pack.CurrentVersion()+" on agents (project)\n") || !strings.Contains(out, "\nProjections: 2\n") {
		t.Fatalf("project status summary header:\n%s", out)
	}
	for _, hidden := range []string{"Projection: ", "Readiness condition:", "Runtime effect:"} {
		if strings.Contains(out, hidden) {
			t.Fatalf("healthy project status summary shows %q:\n%s", hidden, out)
		}
	}
}

func TestIssue1087DriftedProjectionAndFalseConditionAppearInStatusOfEveryPack(t *testing.T) {
	pack := testsupport.SkillVariantDependencies("drift")
	opts, project := installIssue1055Project(t, pack)
	skill, err := os.OpenFile(filepath.Join(project, ".agents", "skills", "guide", "SKILL.md"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skill.WriteString("local edit\n"); err != nil {
		t.Fatal(err)
	}
	if err := skill.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := executeCommand(t, NewRootCommand(opts), "status", "--project")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	var projections, conditions []string
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "Projection: "); ok {
			projections = append(projections, rest)
		}
		if rest, ok := strings.CutPrefix(line, "Readiness condition: "); ok {
			conditions = append(conditions, rest)
		}
	}
	if len(projections) != 1 || strings.Fields(projections[0])[0] != "skill:guide" || lineField(projections[0], "health") != "drifted" {
		t.Fatalf("drifted project status summary projections:\n%s", out)
	}
	integrity := false
	for _, condition := range conditions {
		if lineField(condition, "value") != "false" {
			t.Fatalf("project status summary shows a condition that is not false:\n%s", out)
		}
		integrity = integrity || lineField(condition, "type") == "projection-integrity"
	}
	if !integrity {
		t.Fatalf("project status summary hides the false projection-integrity condition:\n%s", out)
	}
}

func lineField(line, key string) string {
	for _, field := range strings.Fields(line) {
		if value, ok := strings.CutPrefix(field, key+"="); ok {
			return value
		}
	}
	return ""
}
