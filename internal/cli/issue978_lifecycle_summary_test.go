package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func newIssue978Fixture(t *testing.T) (syntheticCLIFixture, string, string) {
	t.Helper()
	pack := testsupport.SkillVariants("summary")
	return newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack), pack.Manifest().ID, pack.CurrentVersion()
}

func assertNoEvidenceLines(t *testing.T, out string) {
	t.Helper()
	for _, hidden := range []string{"Digest:", "Intent revision:", "Definition:", "Binding:", "Root selection:", "All selection:", "Resource graph:", "Readiness condition:", "Observed evidence:", "Pending evidence:", "Contract diff baseline:", "Action facts:", "Apply result facts:", "Evidence:"} {
		if strings.Contains(out, hidden) {
			t.Fatalf("Lifecycle summary shows %q:\n%s", hidden, out)
		}
	}
}

func TestIssue978DefaultPreviewIsALifecycleSummary(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--resource", "skill:guide", "--dry-run")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	for _, want := range []string{"Activation dry-run plan plan-", "Pack: " + packID + " " + version, "Surface: agents", "Selection mode: custom", "Selection root: skill:guide", "Contract diff: added=", "Expected readiness:", "Plan disposition: applicable", "Phase: reversible-local (approval required)", "  - copy complete skill guide at "} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary missing %q:\n%s", want, out)
		}
	}
	if lines := strings.Count(out, "\n"); lines > 20 {
		t.Fatalf("one-skill summary has %d lines:\n%s", lines, out)
	}
}

func TestIssue978ApplyEndsWithOneResultLineAndRepeatIsOneLine(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes")
	if err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	if want := "\nActivated " + packID + " " + version + " on agents: 1 projection verified\n"; !strings.HasSuffix(out, want) {
		t.Fatalf("Apply does not end with %q:\n%s", want, out)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes")
	if want := packID + " " + version + " on agents is already active; no changes\n"; err != nil || out != want {
		t.Fatalf("no-op activate: err=%v\ngot %q\nwant %q", err, out, want)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "deactivate", packID, "--surface", "agents", "--yes")
	if want := "\nDeactivated " + packID + " " + version + " on agents: 1 projection removed\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("deactivate: err=%v\n%s", err, out)
	}
}

func TestIssue978BlockedPreviewShowsEachBlockerBeforeTheDisposition(t *testing.T) {
	fixture, packID, _ := newIssue978Fixture(t)
	foreign := filepath.Join(fixture.home, ".agents", "skills", "guide")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("foreign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--dry-run")
	if err == nil {
		t.Fatalf("blocked preview succeeded:\n%s", out)
	}
	blocker, disposition := strings.Index(out, "Blocker: ownership skill:guide — "), strings.Index(out, "Plan disposition: blocked")
	if blocker < 0 || disposition < blocker || strings.Contains(out, "Phase:") {
		t.Fatalf("blocked summary:\n%s", out)
	}
}

func TestIssue978StatusShowsOnlyProjectionsThatNeedAttention(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", packID, "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	out, err := executeCommand(t, NewRootCommand(fixture.options), "status", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	if !strings.HasPrefix(out, packID+" "+version+" on agents\n") || !strings.HasSuffix(out, "Pending human actions: none\n") || strings.Contains(out, "Projection: ") {
		t.Fatalf("verified status summary:\n%s", out)
	}
	if err := os.RemoveAll(filepath.Join(fixture.home, ".agents", "skills", "guide")); err != nil {
		t.Fatal(err)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "status", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("status after removal: %v\n%s", err, out)
	}
	if strings.Count(out, "Projection: ") != 1 || !strings.Contains(out, "Projection: skill:guide target=") || !strings.Contains(out, "health=missing") {
		t.Fatalf("missing projection status summary:\n%s", out)
	}
}

func TestIssue978ProjectInstallIsALifecycleSummary(t *testing.T) {
	fixture, packID, version := newIssue978Fixture(t)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--dry-run")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	for _, want := range []string{"Project install dry-run", "Pack: " + packID + " " + version, "Selection: all", "Projection: skill:guide -> .agents/skills/guide", "Blockers: none", "Disposition: previewable"} {
		if !strings.Contains(out, want) {
			t.Fatalf("project summary missing %q:\n%s", want, out)
		}
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--yes")
	if want := "\nInstalled " + packID + " " + version + " on agents in project: 1 projection verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("install: err=%v\n%s", err, out)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "install", packID, "--surface", "agents", "--yes")
	if want := packID + " " + version + " on agents is already installed in the project; no changes\n"; err != nil || out != want {
		t.Fatalf("no-op install: err=%v\ngot %q\nwant %q", err, out, want)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "uninstall", packID, "--surface", "agents", "--yes")
	if want := "\nUninstalled " + packID + " " + version + " on agents in project: 1 projection removed\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("uninstall: err=%v\n%s", err, out)
	}
}

func TestIssue978VerboseWithJSONIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		{"activate", "matty", "--surface", "agents", "--verbose"},
		{"activate", "matty", "--surface", "agents", "--project", "--verbose"},
		{"update", "matty", "--surface", "agents", "--verbose"},
		{"deactivate", "matty", "--surface", "agents", "--verbose"},
		{"install", "matty", "--surface", "agents", "--dry-run", "--verbose"},
		{"uninstall", "matty", "--verbose"},
		{"status", "matty", "--surface", "agents", "--verbose"},
	} {
		assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, args[0])
	}
}

func TestIssue978VerboseStatusNeedsOnePack(t *testing.T) {
	for _, args := range [][]string{{"status", "--verbose"}, {"status", "--project", "--verbose"}} {
		out, err := executeCommand(t, NewRootCommand(bareOptions(t)), args...)
		if err == nil || failurecode.Of(err) != failurecode.UsageError || !strings.Contains(err.Error(), "--verbose is valid only for status of one pack") {
			t.Fatalf("%v: err=%v\n%s", args, err, out)
		}
	}
}

func assertLinesInOrder(t *testing.T, out string, lines ...string) {
	t.Helper()
	rest := out
	for _, line := range lines {
		index := strings.Index(rest, line)
		if index < 0 {
			t.Fatalf("missing %q after the earlier lines:\n%s", line, out)
		}
		rest = rest[index+len(line):]
	}
}

func TestIssue978DefaultPreviewShowsPromptAuthority(t *testing.T) {
	pack := testsupport.CapabilityRich("authority").WithSurfaces(testsupport.SurfaceAgents).WithAgentPermissions("reviewer", "network")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.ID(), "--surface", "agents", "--client", "codex", "--resource", "agent:reviewer", "--dry-run")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	assertLinesInOrder(t, out,
		"Authority origin: network pack="+pack.ID()+" resource=agent:reviewer root=agent:reviewer dependency_chain=agent:reviewer\n",
		"Invocation-time prompt authority: network\n",
		"Plan disposition: applicable\n",
		"  - write Codex agent reviewer at global scope in ",
	)
}

func TestIssue978AuthorityOriginsNameRuntimeAuthorityAndEffects(t *testing.T) {
	skill := capabilitypack.ResourceIdentity{Kind: "skill", ID: "deploy"}
	var out strings.Builder
	err := writeAuthorityOrigins(&out, []capabilitypack.SensitiveEffectOrigin{{
		Pack: "runtime", Resource: skill, Root: skill, DependencyChain: []capabilitypack.ResourceIdentity{skill},
		PromptAuthorities:  []string{"deploy"},
		RuntimeAuthorities: []capabilitypack.RuntimeAuthorityOrigin{{ModeID: "ship", Kind: capabilitypack.RuntimeAuthorityFilesystemWrite, Scope: capabilitypack.RuntimeScopeConsumerProject}},
		RuntimeEffects:     []capabilitypack.RuntimeEffectOrigin{{ModeID: "ship", Kind: capabilitypack.RuntimeEffectConsumerProjectFileChange}},
	}})
	want := "Authority origin: deploy pack=runtime resource=skill:deploy root=skill:deploy dependency_chain=skill:deploy\n" +
		"Runtime authority origin: mode=ship kind=filesystem_write scope=consumer_project pack=runtime resource=skill:deploy root=skill:deploy dependency_chain=skill:deploy\n" +
		"Sensitive effect origin: mode=ship kind=consumer_project_file_change scope=none pack=runtime resource=skill:deploy root=skill:deploy dependency_chain=skill:deploy\n"
	if err != nil || out.String() != want {
		t.Fatalf("authority origins: err=%v\ngot:\n%s\nwant:\n%s", err, out.String(), want)
	}
}

func TestIssue978DefaultUpdatePreviewNamesTheVersionChangeAndActions(t *testing.T) {
	pack := testsupport.SkillVariants("summary-update", testsupport.SurfaceAgents)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	id, current := pack.ID(), pack.CurrentVersion()
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", id, "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	candidate := pack.Candidate().WithVariantBytes(testsupport.SurfaceAgents, "references/detail.md", []byte("updated detail\n"))
	if err := candidate.WriteCatalog(fixture.catalogRoot); err != nil {
		t.Fatal(err)
	}
	next := candidate.CurrentVersion()
	out, err := executeCommand(t, NewRootCommand(fixture.options), "update", id, "--surface", "agents", "--dry-run")
	if err != nil {
		t.Fatalf("update preview: %v\n%s", err, out)
	}
	assertNoEvidenceLines(t, out)
	assertLinesInOrder(t, out,
		"Update dry-run plan plan-",
		"\nPack: "+id+" "+next+"\n",
		"Version: "+current+" -> "+next+" (catalog-current)\n",
		"Plan disposition: applicable\n",
		"Phase: reversible-local (approval required)\n",
		"  - copy complete skill guide at ",
	)
	out, err = executeCommand(t, NewRootCommand(fixture.options), "update", id, "--surface", "agents", "--yes")
	if want := "\nUpdated " + id + " " + next + " on agents: 1 projection verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("update: err=%v\n%s", err, out)
	}
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", id, "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	projectCandidate := candidate.Candidate()
	if err := projectCandidate.WriteCatalog(fixture.catalogRoot); err != nil {
		t.Fatal(err)
	}
	out, err = executeCommand(t, NewRootCommand(fixture.options), "update", id, "--surface", "agents", "--project", "--yes")
	if want := "\nUpdated " + id + " " + projectCandidate.CurrentVersion() + " on agents in project: 1 projection verified\n"; err != nil || !strings.HasSuffix(out, want) {
		t.Fatalf("project update: err=%v\n%s", err, out)
	}
}

func TestIssue978MixedPreviewListsBlockersAndApplicableActions(t *testing.T) {
	pack := testsupport.CapabilityRich("summary-mixed").WithSurfaces(testsupport.SurfaceAgents)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	foreign := filepath.Join(fixture.home, ".agents", "skills", "helper")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "SKILL.md"), []byte("foreign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.ID(), "--surface", "agents", "--client", "codex", "--resource", "agent:reviewer", "--dry-run")
	if err == nil {
		t.Fatalf("mixed preview succeeded:\n%s", out)
	}
	assertNoEvidenceLines(t, out)
	assertLinesInOrder(t, out,
		"Blocker: ownership skill:helper — ",
		"Plan disposition: mixed\n",
		"Applicable actions (not applied while required blockers remain):\n",
		"Phase: reversible-local (approval required)\n",
		"  - write Codex agent reviewer at global scope in ",
	)
}

func TestIssue978LongProjectListsBecomeCountsUnlessVerbose(t *testing.T) {
	var planned []capabilitypack.ProjectProjectionPlan
	var removed []capabilitypack.ProjectProjectionStatus
	for i := range 7 {
		resource := capabilitypack.ResourceIdentity{Kind: "skill", ID: fmt.Sprintf("s%d", i)}
		target := ".agents/skills/" + resource.ID
		planned = append(planned, capabilitypack.ProjectProjectionPlan{Resource: resource, Target: target})
		removed = append(removed, capabilitypack.ProjectProjectionStatus{Resource: resource, Target: target})
	}
	agent := capabilitypack.ResourceIdentity{Kind: "agent", ID: "reviewer"}
	removed = append(removed, capabilitypack.ProjectProjectionStatus{Resource: agent, Target: ".claude/agents/reviewer.md"})
	render := func(fn func(*cobra.Command) error) string {
		t.Helper()
		cmd := &cobra.Command{}
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := fn(cmd); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	install := render(func(cmd *cobra.Command) error {
		return renderProjectInstallSummary(cmd, capabilitypack.JSONProjectInstallPreview{Projections: planned, Retirements: planned[:2]}, "Project install", true)
	})
	if !strings.Contains(install, "Projections: 7 skills to .agents/skills (--verbose for the list)\n") || strings.Contains(install, "Projection: ") || strings.Count(install, "Retirement: ") != 2 {
		t.Fatalf("install summary:\n%s", install)
	}
	uninstall := render(func(cmd *cobra.Command) error {
		return renderProjectUninstallPreview(cmd, capabilitypack.JSONProjectUninstallPreview{Projections: removed}, true, false)
	})
	if !strings.Contains(uninstall, "Remove projections: 7 skills from .agents/skills; 1 agent from .claude/agents (--verbose for the list)\n") || strings.Contains(uninstall, "Remove projection: ") {
		t.Fatalf("uninstall summary:\n%s", uninstall)
	}
	verbose := render(func(cmd *cobra.Command) error {
		return renderProjectUninstallPreview(cmd, capabilitypack.JSONProjectUninstallPreview{Projections: removed}, true, true)
	})
	if strings.Count(verbose, "Remove projection: ") != 8 || strings.Contains(verbose, "--verbose for the list") {
		t.Fatalf("verbose uninstall:\n%s", verbose)
	}
}
