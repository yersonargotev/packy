package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

// issue1011ApprovalDeclined is the wire value a declined approval prompt
// reports.
const issue1011ApprovalDeclined = failurecode.Code("approval_declined")

// issue1011Decline is one approval prompt a person declines: setup prepares
// the workstation and the terminal answers, and args is the declined command.
type issue1011Decline struct {
	name    string
	setup   func(*testing.T) (app.Options, *fakeTerminal, []string)
	report  string
	schema  string
	project bool
	message *regexp.Regexp // the human error line, unchanged by #1011
}

// issue1011ProjectInstalled installs a synthetic Pack in a Git project.
func issue1011ProjectInstalled(t *testing.T, pack testsupport.Fixture, installArgs ...string) (app.Options, *fakeTerminal) {
	t.Helper()
	terminal := &fakeTerminal{interactive: true, approve: true}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	if len(installArgs) > 0 {
		if out, err := executeCommand(t, NewRootCommand(fixture.options), installArgs...); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
	}
	return fixture.options, terminal
}

// issue1011ProjectActivationPending installs a Pack whose project lock
// declares a personal activation consent that is not yet given.
func issue1011ProjectActivationPending(t *testing.T) (app.Options, *fakeTerminal, string) {
	t.Helper()
	fixture := testsupport.CapabilityRich("issue1011")
	opts, terminal := issue1011ProjectInstalled(t, fixture, "install", fixture.ID(), "--surface", "claude", "--resource", "skill:helper")
	project, err := opts.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	installation, err := lifecycle.LoadProjectInstallation(projectcontract.Files{}, project)
	if err != nil {
		t.Fatal(err)
	}
	installation.Lock.Receipts[0].Sensitive = []receipt.ProjectSensitiveDisclosure{{
		Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceClaude,
		Resource: pack.ResourceIdentity{Kind: "skill", ID: "helper"}, Detail: "host-owned-runtime-consent",
	}}
	lock, err := json.MarshalIndent(installation.Lock, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), append(lock, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return opts, terminal, fixture.ID()
}

func issue1011ProjectActivated(t *testing.T) (app.Options, *fakeTerminal, string) {
	t.Helper()
	opts, terminal, packID := issue1011ProjectActivationPending(t)
	if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "claude", "--project"); err != nil {
		t.Fatalf("activate --project: %v\n%s", err, out)
	}
	return opts, terminal, packID
}

// issue1011ProjectUpdateWithRetirement installs a Pack whose candidate
// retires an installed dependency, so its update has a destructive-cleanup
// phase.
func issue1011ProjectUpdateWithRetirement(t *testing.T) (app.Options, *fakeTerminal, string) {
	t.Helper()
	workflow := testsupport.ResourceIdentity{Kind: "skill", ID: "workflow"}
	helper := testsupport.ResourceIdentity{Kind: "skill", ID: "helper"}
	pack := testsupport.CapabilityRich("issue1011").WithRetainedRequirements(workflow, helper)
	opts, terminal := issue1011ProjectInstalled(t, pack, "install", pack.ID(), "--surface", "claude", "--resource", workflow.String())
	if err := pack.Candidate().WithRetainedRequirements(workflow).WriteCatalog(opts.CatalogRoot); err != nil {
		t.Fatal(err)
	}
	return opts, terminal, pack.ID()
}

func issue1011Answers(terminal *fakeTerminal, answers ...bool) {
	terminal.calls, terminal.prompts, terminal.answers = 0, nil, answers
}

// issue1011Declines lists every explicit decline of an approval prompt in
// internal/cli/pack.go that a command reaches with --json.
func issue1011Declines() []issue1011Decline {
	projectFailure := func(name string, message string, setup func(*testing.T) (app.Options, *fakeTerminal, []string)) issue1011Decline {
		return issue1011Decline{name: name, setup: setup, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, message: regexp.MustCompile("^" + regexp.QuoteMeta(message) + "\n$")}
	}
	return []issue1011Decline{
		{
			name: "global activation plan",
			setup: func(t *testing.T) (app.Options, *fakeTerminal, []string) {
				terminal := &fakeTerminal{interactive: true}
				pack := testsupport.SkillVariants("issue1011")
				fixture := newSyntheticCLIFixture(t, terminal, pack)
				issue1011Answers(terminal, false)
				return fixture.options, terminal, []string{"activate", pack.ID(), "--surface", "agents"}
			},
			report: "pack-lifecycle-failure", schema: "pack-lifecycle.schema.json",
			message: regexp.MustCompile("^activation cancelled; plan plan-[0-9a-f]+ was not approved\n$"),
		},
		projectFailure("project installation", "project installation was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			pack := testsupport.CapabilityRich("issue1011")
			opts, terminal := issue1011ProjectInstalled(t, pack)
			issue1011Answers(terminal, false)
			return opts, terminal, []string{"install", pack.ID(), "--surface", "claude", "--resource", "skill:helper"}
		}),
		projectFailure("project activation consent", "project activation cancelled; trust was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectActivationPending(t)
			issue1011Answers(terminal, false)
			return opts, terminal, []string{"activate", packID, "--surface", "claude", "--project"}
		}),
		projectFailure("personal project deactivation", "personal project deactivation was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectActivated(t)
			issue1011Answers(terminal, false)
			return opts, terminal, []string{"deactivate", packID, "--surface", "claude", "--project"}
		}),
		projectFailure("project uninstall deactivation", "personal project deactivation was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectActivated(t)
			issue1011Answers(terminal, false)
			return opts, terminal, []string{"uninstall", packID}
		}),
		projectFailure("project uninstall", "project uninstall was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectActivated(t)
			issue1011Answers(terminal, true, false)
			return opts, terminal, []string{"uninstall", packID}
		}),
		projectFailure("project update", "project update was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectUpdateWithRetirement(t)
			issue1011Answers(terminal, false)
			return opts, terminal, []string{"update", packID, "--surface", "claude", "--project"}
		}),
		projectFailure("project update destructive cleanup", "project update destructive-cleanup phase was not approved", func(t *testing.T) (app.Options, *fakeTerminal, []string) {
			opts, terminal, packID := issue1011ProjectUpdateWithRetirement(t)
			issue1011Answers(terminal, true, false)
			return opts, terminal, []string{"update", packID, "--surface", "claude", "--project"}
		}),
		{
			name: "controlled check result",
			setup: func(t *testing.T) (app.Options, *fakeTerminal, []string) {
				check := newIssue977Check(t)
				check.terminal.echo = false
				issue1011Answers(check.terminal, false)
				return check.options, check.terminal, []string{"check", check.packID, "--surface", "agents", "--result", "positive"}
			},
			report: "command-failure", schema: "command-failure.schema.json",
			message: regexp.MustCompile("^controlled runtime check result was not approved\n$"),
		},
	}
}

func TestIssue1011DeclinedApprovalReportsApprovalDeclined(t *testing.T) {
	for _, decline := range issue1011Declines() {
		t.Run(decline.name, func(t *testing.T) {
			opts, terminal, args := decline.setup(t)
			last := assertFailureReport(t, failureTrigger{
				options: func(*testing.T) app.Options { return opts },
				args:    args, report: decline.report, schema: decline.schema,
				project: decline.project, code: issue1011ApprovalDeclined,
			}, args[0])
			if terminal.calls != len(terminal.answers) {
				t.Fatalf("asked %d approvals, want %d: %q", terminal.calls, len(terminal.answers), terminal.prompts)
			}
			var report struct {
				Error failurecode.Error `json:"error"`
			}
			if err := json.Unmarshal([]byte(last), &report); err != nil {
				t.Fatal(err)
			}
			if !decline.message.MatchString(report.Error.Message + "\n") {
				t.Fatalf("error.message = %q, want %v", report.Error.Message, decline.message)
			}
		})
	}
}

func TestIssue1011DeclinedApprovalKeepsHumanOutput(t *testing.T) {
	for _, decline := range issue1011Declines() {
		t.Run(decline.name, func(t *testing.T) {
			opts, terminal, args := decline.setup(t)
			var stdout, stderr bytes.Buffer
			if status := Execute(context.Background(), opts, args, &stdout, &stderr); status != 1 {
				t.Fatalf("%v: status=%d stderr=%q", args, status, stderr.String())
			}
			if !decline.message.MatchString(stderr.String()) {
				t.Fatalf("%v: stderr = %q, want %v", args, stderr.String(), decline.message)
			}
			if terminal.calls != len(terminal.answers) {
				t.Fatalf("asked %d approvals, want %d: %q", terminal.calls, len(terminal.answers), terminal.prompts)
			}
		})
	}
}
