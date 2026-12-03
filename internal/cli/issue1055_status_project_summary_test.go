package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func installIssue1055Project(t *testing.T, pack testsupport.Fixture) (app.Options, string) {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", pack.ID(), "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	return fixture.options, project
}

func TestIssue1055HealthyProjectStatusListsNoProjectionOrCondition(t *testing.T) {
	pack := testsupport.SkillVariantDependencies("healthy")
	opts, _ := installIssue1055Project(t, pack)
	out, err := executeCommand(t, NewRootCommand(opts), "status", pack.ID(), "--surface", "agents", "--project")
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

func TestIssue1055DriftedProjectionAndFalseConditionAppearAlone(t *testing.T) {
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
	out, err := executeCommand(t, NewRootCommand(opts), "status", pack.ID(), "--surface", "agents", "--project")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if strings.Count(out, "Projection: ") != 1 || !strings.Contains(out, "Projection: skill:guide target=") || !strings.Contains(out, " health=drifted ") {
		t.Fatalf("drifted project status summary projections:\n%s", out)
	}
	conditions := 0
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "Readiness condition: ") {
			continue
		}
		conditions++
		if !strings.Contains(line, " value=false ") {
			t.Fatalf("project status summary shows a condition that is not false:\n%s", out)
		}
	}
	if conditions == 0 || !strings.Contains(out, "Readiness condition: type=projection-integrity ") {
		t.Fatalf("project status summary hides the false projection-integrity condition:\n%s", out)
	}
	verbose, err := executeCommand(t, NewRootCommand(opts), "status", pack.ID(), "--surface", "agents", "--project", "--verbose")
	if err != nil {
		t.Fatalf("verbose status: %v\n%s", err, verbose)
	}
	if !strings.Contains(verbose, " value=true ") || !strings.Contains(verbose, " value=unknown ") {
		t.Fatalf("verbose project status lacks the true and unknown conditions:\n%s", verbose)
	}
}

func TestIssue1055ProjectVerboseJSONIsAUsageError(t *testing.T) {
	args := []string{"status", "matty", "--surface", "agents", "--project", "--verbose"}
	assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, "status")
}
