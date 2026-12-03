package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue1020Drift(t *testing.T, skill string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: helper\ndescription: Edited.\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func issue1020Blocker(t *testing.T, opts app.Options, args ...string) (string, string, map[string]any) {
	t.Helper()
	text, err := executeCommand(t, NewRootCommand(opts), append(args, "--dry-run")...)
	if err == nil {
		t.Fatalf("%v did not block:\n%s", args, text)
	}
	report, _ := executeCommand(t, NewRootCommand(opts), append(args, "--dry-run", "--json")...)
	var failure struct {
		Plan struct {
			Blockers []map[string]any `json:"blockers"`
		} `json:"plan"`
	}
	if err := json.Unmarshal([]byte(report), &failure); err != nil || len(failure.Plan.Blockers) != 1 {
		t.Fatalf("%v blockers: %v\n%s", args, err, report)
	}
	return text, report, failure.Plan.Blockers[0]
}

func TestIssue1020DriftedSkillDeactivationNamesForce(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper", "--yes")
	issue1020Drift(t, helper)

	deactivate := []string{"deactivate", alpha.ID(), "--surface", "agents"}
	text, _, blocker := issue1020Blocker(t, opts, deactivate...)
	detail := "preserved skill:helper because it is drifted, ambiguous, unmanaged, or ownership no longer matches"
	remediation := "run `packy deactivate alpha --surface agents --force` to remove it"
	if want := "Blocker: ownership skill:helper — " + detail + "\n  Remediation: " + remediation + "\n"; !strings.Contains(text, want) {
		t.Fatalf("summary does not print %q:\n%s", want, text)
	}
	if blocker["detail"] != detail || blocker["remediation"] != remediation {
		t.Fatalf("JSON blocker = %v", blocker)
	}

	issue990Run(t, opts, append(deactivate, "--force", "--yes")...)
	issue990RequireAbsent(t, helper)
}

func TestIssue1020DriftedSkillActivationNamesUpdateForce(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	activate := []string{"activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper"}
	issue990Run(t, opts, append(activate, "--yes")...)
	issue1020Drift(t, helper)

	text, report, blocker := issue1020Blocker(t, opts, activate...)
	remediation := "run `packy update alpha --surface agents --force` to replace it with the Pack's content"
	if !strings.Contains(text, "\n  Remediation: "+remediation+"\n") || blocker["remediation"] != remediation {
		t.Fatalf("drifted activation does not name update --force: %v\n%s", blocker, text)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateStructuredOutput(t, root, "pack-lifecycle.schema.json", []byte(report)); err != nil {
		t.Fatalf("blocked report does not validate: %v\n%s", err, report)
	}

	issue990Run(t, opts, "update", alpha.ID(), "--surface", "agents", "--force", "--yes")
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Projections: 1 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
}

func TestIssue1020DiscoveryGuidanceSurvivesOutsideTheLifecycleSummary(t *testing.T) {
	guidance := "in these discovery roots, or use distinct native skill names"
	for _, scope := range []string{"global", "project"} {
		t.Run(scope, func(t *testing.T) {
			pack := testsupport.SkillVariants("coexist", testsupport.SurfaceAgents)
			fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
			opts := fixture.options
			project := t.TempDir()
			writeTestGitWorktree(t, project)
			opts.Getwd = func() (string, error) { return project, nil }
			install, root, scoped := "activate", fixture.home, []string{}
			if scope == "project" {
				install, root, scoped = "install", project, []string{"--project"}
			}
			issue990Run(t, opts, install, pack.ID(), "--surface", "agents")
			foreign := filepath.Join(root, ".agents", "skills", "foreign-directory")
			if err := os.MkdirAll(foreign, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("---\nname: guide\ndescription: unmanaged\n---\nforeign body\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				append([]string{"status", pack.ID(), "--surface", "agents"}, scoped...),
				append([]string{"status", pack.ID(), "--surface", "agents", "--json"}, scoped...),
			} {
				out, _ := executeCommand(t, NewRootCommand(opts), args...)
				if !strings.Contains(out, guidance) {
					t.Fatalf("%v drops the discovery guidance:\n%s", args, out)
				}
			}
			if scope == "project" {
				out, err := executeCommand(t, NewRootCommand(opts), "activate", pack.ID(), "--surface", "agents", "--project", "--dry-run")
				if err == nil || !strings.Contains(out+err.Error(), guidance) {
					t.Fatalf("project activation drops the discovery guidance: %v\n%s", err, out)
				}
			}
		})
	}
}
