package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/workstation"
)

type alwaysUsableAdapter struct{ delegate capabilitypack.SurfaceAdapter }

type controlledCheckHostAdapter struct {
	delegate    capabilitypack.SurfaceAdapter
	hostVersion string
}

func (a *controlledCheckHostAdapter) InspectSurface(ctx context.Context, transition capabilitypack.SurfaceTransition) (capabilitypack.SurfaceInspection, error) {
	inspection, err := a.delegate.InspectSurface(ctx, transition)
	inspection.ControlledCheck.HostVersion = a.hostVersion
	return inspection, err
}

func (a *controlledCheckHostAdapter) ApplyProjections(ctx context.Context, actions []capabilitypack.ProjectionAction) *capabilitypack.ProjectionActionError {
	return a.delegate.ApplyProjections(ctx, actions)
}

func (a alwaysUsableAdapter) InspectSurface(ctx context.Context, transition capabilitypack.SurfaceTransition) (capabilitypack.SurfaceInspection, error) {
	inspection, err := a.delegate.InspectSurface(ctx, transition)
	inspection.Readiness = capabilitypack.ReadinessObservation{AuthorizationObserved: true, Authorized: true, UsabilityObserved: true, Usable: true, Evidence: []string{"fake runtime loaded capability"}}
	return inspection, err
}

func TestParseSurfaceAliasesAcceptsRepeatableQualifiedAliases(t *testing.T) {
	if aliases, err := parseSurfaceAliases(nil); err != nil || aliases != nil {
		t.Fatalf("omitted aliases = %+v, err=%v; want nil intent-preserving input", aliases, err)
	}
	aliases, err := parseSurfaceAliases([]string{"skill:build=synthetic-build", "agent:reviewer=synthetic-reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	want := []capabilitypack.SurfaceAlias{{Kind: "skill", ID: "build", Name: "synthetic-build"}, {Kind: "agent", ID: "reviewer", Name: "synthetic-reviewer"}}
	if !reflect.DeepEqual(aliases, want) {
		t.Fatalf("aliases = %+v, want %+v", aliases, want)
	}
}

func TestParseSurfaceAliasesRejectsMalformedInput(t *testing.T) {
	for _, input := range []string{"build", "skill:build", "command:=name", ":build=name", "skill:build=", "skill:build=name=extra"} {
		t.Run(input, func(t *testing.T) {
			if _, err := parseSurfaceAliases([]string{input}); err == nil || !strings.Contains(err.Error(), "--alias") {
				t.Fatalf("parse error = %v", err)
			}
		})
	}
}

func TestReadinessValuePreservesUnknown(t *testing.T) {
	for _, value := range []capabilitypack.ReadinessValue{capabilitypack.ReadinessTrue, capabilitypack.ReadinessFalse, capabilitypack.ReadinessUnknown} {
		if got := readinessValue(value); got != string(value) {
			t.Fatalf("readinessValue(%q) = %q, want %q", value, got, value)
		}
	}
}

func TestPackLifecycleJSONPreviewUsesCanonicalStructuredContract(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("json-preview")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	before := snapshotTree(t, fixture.home)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var report capabilitypack.JSONLifecyclePlan
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid lifecycle JSON: %v\n%s", err, out)
	}
	if report.SchemaVersion != capabilitypack.LifecycleJSONSchemaVersion || report.Report != "pack-lifecycle-preview" || !report.DryRun || report.Operation != capabilitypack.OperationActivate || report.Contract.Bindings == nil || report.Contract.Exclusions == nil || report.Contract.OptionalModes == nil || report.Contract.PromptAuthorities == nil || report.Aliases == nil || report.Phases == nil || report.Blockers == nil || report.PendingHumanActions == nil || report.Evidence == nil || report.PendingEvidence == nil {
		t.Fatalf("incomplete lifecycle contract: %#v", report)
	}
	if terminal.calls != 0 || snapshotTree(t, fixture.home) != before {
		t.Fatal("JSON dry-run prompted or mutated sandbox")
	}
}

func TestPackLifecycleJSONFailureIsStructuredAndEffectFree(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("json-failure")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	before := snapshotTree(t, fixture.home)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents", "--alias", "command:missing=alias", "--json")
	if err == nil {
		t.Fatal("invalid alias unexpectedly succeeded")
	}
	var failure capabilitypack.JSONLifecycleFailure
	if json.Unmarshal([]byte(out), &failure) != nil || failure.Report != "pack-lifecycle-failure" || failure.Stage != "preview" || failure.ActionsExecuted == nil || *failure.ActionsExecuted != 0 || failure.ApprovalRequested == nil || *failure.ApprovalRequested {
		t.Fatalf("failure contract=%#v\n%s", failure, out)
	}
	if terminal.calls != 0 || snapshotTree(t, fixture.home) != before {
		t.Fatal("blocked JSON preview prompted or mutated sandbox")
	}
}

func TestPackLifecycleJSONCancellationReportsRequestedApprovalAndZeroEffects(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: false}
	pack := testsupport.SkillVariants("json-cancel")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	before := snapshotTree(t, fixture.home)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents", "--json")
	if err == nil {
		t.Fatal("cancelled activation unexpectedly succeeded")
	}
	var failure capabilitypack.JSONLifecycleFailure
	if json.Unmarshal([]byte(out), &failure) != nil || failure.Stage != "approval" || failure.Plan == nil || failure.ApprovalRequested == nil || !*failure.ApprovalRequested || failure.ActionsExecuted == nil || *failure.ActionsExecuted != 0 {
		t.Fatalf("cancellation report: %#v\n%s", failure, out)
	}
	if terminal.calls != 1 || snapshotTree(t, fixture.home) != before {
		t.Fatal("cancelled JSON activation mutated sandbox or requested extra approval")
	}
}

func (a alwaysUsableAdapter) ApplyProjections(ctx context.Context, actions []capabilitypack.ProjectionAction) *capabilitypack.ProjectionActionError {
	return a.delegate.ApplyProjections(ctx, actions)
}

func alwaysUsableAdapters(t *testing.T, opts Options) map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	t.Helper()
	layout := resolvePackTestLayout(t, opts.Env)
	catalogRoot := opts.catalogRootOverride
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: alwaysUsableAdapter{delegate: agents.NewSurfaceAdapter(catalogRoot, layout.skills.Root(), layout.agents.RolesDir(), "")},
	}
}

type packTestLayout struct {
	packyHome string
	state     capabilitypack.StateLayout
	skills    skilllayout.GlobalLayout
	agents    agents.CanonicalLayout
}

func resolvePackTestLayout(t *testing.T, env Env) packTestLayout {
	t.Helper()
	snapshot, err := workstation.Resolve(workstation.Inputs{
		Home:              env.Getenv("HOME"),
		ConfigurationHome: env.Getenv("XDG_CONFIG_HOME"),
	}, workstation.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return packTestLayout{
		packyHome: snapshot.PackyHome(),
		state:     capabilitypack.NewStateLayout(snapshot.PackyHome()),
		skills:    skilllayout.NewGlobalLayout(snapshot.Home()),
		agents:    agents.NewCanonicalLayout(snapshot.Home()),
	}
}

func TestPackVerbHelpUsesFlatCommandPaths(t *testing.T) {
	opts, _, _ := sandboxOptions(t)
	for _, verb := range []string{"list", "show", "check", "activate", "install", "update", "status", "deactivate", "uninstall"} {
		t.Run(verb, func(t *testing.T) {
			out, err := executeCommand(t, NewRootCommand(opts), verb, "--help")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "packy "+verb) || strings.Contains(out, "packy pack") {
				t.Fatalf("%s help does not use the flat path:\n%s", verb, out)
			}
			if strings.Contains(out, "Common tasks") {
				t.Fatalf("%s help duplicates root common tasks:\n%s", verb, out)
			}
		})
	}
}

func TestControlledRuntimeCheckIsExplicitPersonalEvidenceAndSatisfiesStrictStatus(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.CapabilityRich("controlled-runtime")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home := fixture.options, fixture.home
	packID := pack.Manifest().ID
	resourceID := "skill:helper"
	layout := resolvePackTestLayout(t, opts.Env)
	catalogRoot := opts.catalogRootOverride
	adapter := &controlledCheckHostAdapter{
		delegate:    agents.NewSurfaceAdapter(catalogRoot, layout.skills.Root(), layout.agents.RolesDir(), ""),
		hostVersion: "agents/v1",
	}
	opts.SurfaceAdapters = map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: adapter}
	if _, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", resourceID); err != nil {
		t.Fatalf("activate synthetic Pack: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(home, ".packy", "packs.json"))
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents")
	if err != nil || !strings.Contains(unknown, "usable=unknown") || !strings.Contains(unknown, "Controlled runtime check: unknown") {
		t.Fatalf("unknown status: err=%v\n%s", err, unknown)
	}
	focusedUnknown, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable")
	if err == nil || !strings.Contains(focusedUnknown, "Focused resource: "+resourceID+" configured=true authorized=unknown usable=unknown") {
		t.Fatalf("focused unknown strict status: err=%v\n%s", err, focusedUnknown)
	}
	preview, err := executeCommand(t, NewRootCommand(opts), "check", packID, "--surface", "agents", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Controlled runtime check dry-run", "Selected resource closure:", "Projection revision:", "Adapter version:", "Observable host version:", "Check instructions:"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("controlled check preview omitted %q:\n%s", want, preview)
		}
	}
	if _, err := executeCommand(t, NewRootCommand(opts), "check", packID, "--surface", "agents", "--result", "positive"); err != nil {
		t.Fatalf("record positive controlled check: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(home, ".packy", "packs.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("controlled check changed installed receipts: err=%v", err)
	}
	if info, err := os.Stat(filepath.Join(home, ".packy", "controlled-checks.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("personal evidence file: info=%v err=%v", info, err)
	}
	current, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--require", "usable")
	if err != nil || !strings.Contains(current, "usable=true") || !strings.Contains(current, "Controlled runtime check: current result=true") {
		t.Fatalf("current positive strict status: err=%v\n%s", err, current)
	}
	focusedCurrent, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable", "--json")
	if err != nil || !strings.Contains(focusedCurrent, `"satisfied":true`) || !strings.Contains(focusedCurrent, `"reason":"runtime-confirmed"`) || !strings.Contains(focusedCurrent, `"controlled-check:`) {
		t.Fatalf("focused current strict JSON status: err=%v\n%s", err, focusedCurrent)
	}
	adapter.hostVersion = "agents/v2"
	focusedStale, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable", "--json")
	if err == nil || !strings.Contains(focusedStale, `"usable":"unknown"`) || !strings.Contains(focusedStale, `"satisfied":false`) || !strings.Contains(focusedStale, `"reason":"runtime-check-stale"`) {
		t.Fatalf("focused stale strict JSON status: err=%v\n%s", err, focusedStale)
	}
	if _, err := executeCommand(t, NewRootCommand(opts), "check", packID, "--surface", "agents", "--result", "negative"); err != nil {
		t.Fatalf("record negative controlled check: %v", err)
	}
	focusedNegative, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable", "--json")
	if err == nil || !strings.Contains(focusedNegative, `"usable":"false"`) || !strings.Contains(focusedNegative, `"satisfied":false`) || !strings.Contains(focusedNegative, `"reason":"runtime-rejected"`) || !strings.Contains(focusedNegative, "rerun the check") {
		t.Fatalf("focused negative strict JSON status: err=%v\n%s", err, focusedNegative)
	}
}

func TestProjectControlledRuntimeCheckDoesNotEnterProjectArtifacts(t *testing.T) {
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.PortableAllSurfaces("project-controlled-runtime")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	packID := pack.Manifest().ID
	opts.Getwd = func() (string, error) { return project, nil }
	if _, err := executeCommand(t, NewRootCommand(opts), "install", packID, "--surface", "agents", "--resource", "instruction:guidance"); err != nil {
		t.Fatalf("install synthetic project Pack: %v", err)
	}
	manifestBefore, err := os.ReadFile(filepath.Join(project, "packy.json"))
	if err != nil {
		t.Fatal(err)
	}
	lockBefore, err := os.ReadFile(filepath.Join(project, "packy.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	checkOutput, err := executeCommand(t, NewRootCommand(opts), "check", packID, "--surface", "agents", "--project", "--result", "negative")
	if err != nil {
		t.Fatalf("record project controlled check: %v", err)
	}
	manifestAfter, _ := os.ReadFile(filepath.Join(project, "packy.json"))
	lockAfter, _ := os.ReadFile(filepath.Join(project, "packy.lock.json"))
	if !bytes.Equal(manifestBefore, manifestAfter) || !bytes.Equal(lockBefore, lockAfter) {
		t.Fatal("controlled check entered project manifest or lock")
	}
	status, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--project")
	if err != nil || !strings.Contains(status, "Controlled runtime check: current result=false") || !strings.Contains(status, "usable=false") {
		t.Fatalf("project negative status: err=%v\ncheck:\n%s\nstatus:\n%s", err, checkOutput, status)
	}
}

func TestObsoletePackRouteIsRejected(t *testing.T) {
	opts, _, _ := sandboxOptions(t)
	out, err := executeCommand(t, NewRootCommand(opts), "pack", "list")
	if err == nil || !strings.Contains(err.Error(), `unknown command "pack"`) {
		t.Fatalf("obsolete route error = %v, output:\n%s", err, out)
	}
}

func TestRootCompletionOffersFlatPackVerbsWithoutPackGroup(t *testing.T) {
	opts, _, _ := sandboxOptions(t)
	out, err := executeCommand(t, NewRootCommand(opts), "__complete", "")
	if err != nil {
		t.Fatal(err)
	}
	var commands []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "Completion ended with directive:") {
			continue
		}
		command, _, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("malformed completion line %q", line)
		}
		commands = append(commands, command)
	}
	want := []string{"activate", "audit", "catalog", "check", "completion", "deactivate", "doctor", "export", "get", "help", "init", "install", "list", "search", "show", "status", "uninstall", "update", "verify", "version"}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("root completion commands = %q, want %q\n%s", commands, want, out)
	}
}

func TestPackLifecycleRejectsInvalidBundleResourceBeforeMutation(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.PortableAllSurfaces("malformed-source")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	missingSource := filepath.Join(fixture.catalogRoot, "packs", pack.ID(), filepath.FromSlash(pack.Manifest().Resources[0].Source))
	if err := os.Remove(missingSource); err != nil {
		t.Fatal(err)
	}
	runner := fixture.options.Runner.(*fakeRunner)
	before := snapshotTree(t, fixture.home)

	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents")
	if err == nil {
		t.Fatalf("expected invalid bundle resource error, got output:\n%s", out)
	}
	for _, want := range []string{"malformed-source", "source", "no such file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error missing %q: %v", want, err)
		}
	}
	if terminal.calls != 0 || len(runner.calls) != 0 {
		t.Fatalf("invalid bundle prompted or ran external effects: prompts=%d calls=%#v", terminal.calls, runner.calls)
	}
	if after := snapshotTree(t, fixture.home); after != before {
		t.Fatalf("invalid bundle mutated HOME\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

type fakeTerminal struct {
	interactive bool
	approve     bool
	calls       int
	onApprove   func()
	answers     []bool
	prompts     []string
	echo        bool // write each prompt to the approval writer, as a real terminal does
}

type versionOutputRunner struct{ output string }

func (r versionOutputRunner) LookPath(name string) (string, error)         { return "/bin/" + name, nil }
func (r versionOutputRunner) Run(context.Context, string, ...string) error { return nil }
func (r versionOutputRunner) RunOutput(context.Context, string, ...string) (string, string, int, error) {
	return r.output, "", 0, nil
}

func TestObservableSurfaceVersionUsesSanitizedHostVersion(t *testing.T) {
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "agents-cli 2.4.1\n"}, "agents"); got != "agents/2.4.1" {
		t.Fatalf("host version = %q", got)
	}
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "TOKEN=secret"}, "agents"); got != "unobservable" {
		t.Fatalf("secret-shaped host output = %q", got)
	}
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "/Users/alice/agents build"}, "agents"); got != "unobservable" {
		t.Fatalf("path-shaped host output = %q", got)
	}
}

func (f *fakeTerminal) Interactive(io.Reader) bool                   { return f.interactive }
func (f *fakeTerminal) InteractiveSession(io.Reader, io.Writer) bool { return f.interactive }
func (f *fakeTerminal) Approve(_ io.Reader, out io.Writer, prompt string) (bool, error) {
	f.calls++
	if f.echo {
		fmt.Fprintln(out, prompt)
	}
	f.prompts = append(f.prompts, prompt)
	if f.onApprove != nil {
		f.onApprove()
	}
	if len(f.answers) >= f.calls {
		return f.answers[f.calls-1], nil
	}
	return f.approve, nil
}

func TestPackActivateAgentsSelectsOneV4ResourceThroughLifecycle(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.CapabilityRich("selective-lifecycle")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
	resourceID := "skill:helper"

	before := snapshotTree(t, home)
	dryRun, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", resourceID, "--resource", resourceID, "--dry-run")
	if err != nil {
		t.Fatalf("selected dry-run failed: %v\n%s", err, dryRun)
	}
	for _, want := range []string{"Activation dry-run plan", "Selection mode: custom", "Selection root: " + resourceID, "copy complete skill helper"} {
		if !strings.Contains(dryRun, want) {
			t.Fatalf("selected dry-run missing %q:\n%s", want, dryRun)
		}
	}
	if strings.Contains(dryRun, "write instruction guidance") {
		t.Fatalf("unselected resource entered dry-run:\n%s", dryRun)
	}
	if got := snapshotTree(t, home); got != before {
		t.Fatalf("selected dry-run mutated sandbox HOME:\n%s", got)
	}

	applied, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", resourceID)
	if err != nil {
		t.Fatalf("selected activation failed: %v\n%s", err, applied)
	}
	if target, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "helper", "SKILL.md")); err != nil || !strings.Contains(string(target), "reviewed helper workflow") {
		t.Fatalf("selected helper tree = %q err=%v", target, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("unselected instructions were projected: %v", err)
	}
	state := readFileString(t, filepath.Join(home, ".packy", "packs.json"))
	for _, want := range []string{`"mode": "custom"`, `"kind": "skill"`, `"id": "helper"`} {
		if !strings.Contains(state, want) {
			t.Fatalf("persisted selection missing %q:\n%s", want, state)
		}
	}

	status, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--verbose")
	if err != nil {
		t.Fatalf("selected status failed: %v\n%s", err, status)
	}
	for _, want := range []string{"Selection mode: custom", "Resource selection: skill:helper role=root dependency_chain=skill:helper", "role=unselected dependency_chain=none"} {
		if !strings.Contains(status, want) {
			t.Fatalf("selected status missing %q:\n%s", want, status)
		}
	}

	jsonStatus, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--json")
	if err != nil {
		t.Fatalf("selected JSON status failed: %v\n%s", err, jsonStatus)
	}
	var report capabilitypack.JSONStatusReport
	if err := json.Unmarshal([]byte(jsonStatus), &report); err != nil {
		t.Fatalf("invalid selected JSON status: %v\n%s", err, jsonStatus)
	}
	if len(report.Entries) != 1 || report.Entries[0].Intent.Selection.Mode != capabilitypack.SelectionCustom {
		t.Fatalf("selected JSON intent = %#v", report.Entries)
	}
	var selected, unselected bool
	for _, resource := range report.Entries[0].ResourceSelections {
		selected = selected || resource.Resource.String() == resourceID && resource.Selected &&
			resource.Role == capabilitypack.ResourceRoleRoot && len(resource.DependencyChain) == 1
		unselected = unselected || !resource.Selected && resource.Role == capabilitypack.ResourceRoleUnselected &&
			len(resource.DependencyChain) == 0
	}
	if !selected || !unselected {
		t.Fatalf("selected JSON resources = %#v", report.Entries[0].ResourceSelections)
	}

	additive, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", "agent:reviewer", "--client", "codex")
	if err != nil {
		t.Fatalf("additive selection failed: %v\n%s", err, additive)
	}
	if _, err := os.Lstat(filepath.Join(home, ".codex", "agents", "reviewer.toml")); err != nil {
		t.Fatalf("additive agent was not projected: %v", err)
	}
	state = readFileString(t, filepath.Join(home, ".packy", "packs.json"))
	for _, want := range []string{`"id": "helper"`, `"id": "reviewer"`} {
		if !strings.Contains(state, want) {
			t.Fatalf("additive selection missing %q:\n%s", want, state)
		}
	}

	deactivated, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents", "--resource", "agent:reviewer")
	if err != nil {
		t.Fatalf("resource-scoped deactivation failed: %v\n%s", err, deactivated)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "agents", "reviewer.toml")); !os.IsNotExist(err) {
		t.Fatalf("removed agent projection remains: %v\n%s", err, deactivated)
	}
	if _, err := os.Lstat(filepath.Join(home, ".agents", "skills", "helper")); err != nil {
		t.Fatalf("remaining helper projection was removed: %v", err)
	}
	repeated, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents", "--resource", "agent:reviewer")
	if want := "The requested resources of " + packID + " " + pack.Manifest().Version + " on agents are already inactive; no changes\n"; err != nil || repeated != want {
		t.Fatalf("repeated resource-scoped deactivation: err=%v\ngot  %q\nwant %q", err, repeated, want)
	}
	if out, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents"); err != nil {
		t.Fatalf("deactivate: %v\n%s", err, out)
	}
	inactive, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents", "--resource", "skill:helper")
	if err != nil || !strings.HasSuffix(inactive, " on agents is already inactive; no changes\n") {
		t.Fatalf("resource-scoped deactivation of an inactive Pack: err=%v\n%s", err, inactive)
	}
}

func TestPackStatusFocusesSelectedResourceAndRequiresFreshUsability(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.CapabilityRich("focused-status")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
	resourceID := "skill:helper"
	opts.SurfaceAdapters = alwaysUsableAdapters(t, opts)

	if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", resourceID); err != nil {
		t.Fatalf("activate selected resource: %v\n%s", err, out)
	}
	before := snapshotTree(t, home)
	out, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable", "--verbose")
	if err != nil {
		t.Fatalf("focused usable status: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Resource readiness: " + resourceID + " role=root",
		"configured=true authorized=true usable=true",
		"Focused resource: " + resourceID + " configured=true authorized=true usable=true",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("focused human status missing %q:\n%s", want, out)
		}
	}
	if got := snapshotTree(t, home); got != before {
		t.Fatalf("focused status mutated sandbox HOME:\nbefore:\n%s\nafter:\n%s", before, got)
	}

	out, err = executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resourceID, "--require", "usable", "--json")
	if err != nil {
		t.Fatalf("focused JSON status: %v\n%s", err, out)
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(out), &document); err != nil {
		t.Fatalf("focused JSON decode: %v\n%s", err, out)
	}
	focused, _ := document["focused_resource"].(map[string]any)
	requirement, _ := document["requirement"].(map[string]any)
	if focused["role"] != "root" || requirement["readiness"] != "usable" || requirement["satisfied"] != true {
		t.Fatalf("focused JSON facts = focused:%#v requirement:%#v", focused, requirement)
	}

	for _, resource := range []string{"malformed", "instruction:missing"} {
		if _, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--resource", resource); err == nil {
			t.Fatalf("focused status unexpectedly accepted %q", resource)
		}
	}
}

func TestPackActivateAgentsSelectedV4ResourceRejectsStalePlanWithoutEffects(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.CapabilityRich("selected-stale")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
	terminal.onApprove = func() {
		target := filepath.Join(home, ".agents", "skills", "helper")
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "operator-owned"), []byte("preserve\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents", "--resource", "skill:helper")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "stale") {
		t.Fatalf("selected stale error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".packy", "packs.json")); !os.IsNotExist(err) {
		t.Fatalf("selected stale plan wrote state: %v", err)
	}
	if got := readFileString(t, filepath.Join(home, ".agents", "skills", "helper", "operator-owned")); got != "preserve\n" {
		t.Fatalf("selected stale plan changed operator content: %q", got)
	}
}

func TestPackActivateAgentsRejectsNonTTYBeforeEffects(t *testing.T) {
	terminal := &fakeTerminal{interactive: false, approve: true}
	pack := testsupport.SkillVariants("non-tty-agents")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", "agents")
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("error = %v\n%s", err, out)
	}
	if terminal.calls != 0 {
		t.Fatalf("non-TTY requested approval")
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".packy", "packs.json")); !os.IsNotExist(err) {
		t.Fatalf("state written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("skills changed: %v", err)
	}
}

func TestPackActivateAgentsAppliesApprovedPlanAndRepeatIsNoOp(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("approved-noop")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
	out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("activate failed: %v\n%s", err, out)
	}
	if terminal.calls != 1 || !strings.Contains(out, ": 1 projection verified") {
		t.Fatalf("unexpected interaction/output: calls=%d\n%s", terminal.calls, out)
	}
	if guidance, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "guide", "SKILL.md")); err != nil || !strings.Contains(string(guidance), "reviewed common") {
		t.Fatalf("synthetic guidance projection = %q, err=%v", guidance, err)
	}
	state, err := os.ReadFile(filepath.Join(home, ".packy", "packs.json"))
	if err != nil || !strings.Contains(string(state), `"receipts": [`) || strings.Contains(string(state), "contributors") || strings.Contains(string(state), "applying_journal") {
		t.Fatalf("state = %s err=%v", state, err)
	}

	out, err = executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents")
	if err != nil {
		t.Fatalf("repeat failed: %v\n%s", err, out)
	}
	if terminal.calls != 1 || !strings.Contains(out, "; no changes") {
		t.Fatalf("repeat was not approval-free no-op: calls=%d\n%s", terminal.calls, out)
	}
}

func TestPackActivateAgentsStalePlanExecutesNoActions(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("stale-agents")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home := fixture.options, fixture.home
	terminal.onApprove = func() {
		target := filepath.Join(home, ".agents", "skills", "guide")
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		_ = os.WriteFile(target, []byte("concurrent change\n"), 0o600)
	}

	_, err := executeCommand(t, NewRootCommand(opts), "activate", pack.Manifest().ID, "--surface", "agents")
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".packy", "packs.json")); !os.IsNotExist(err) {
		t.Fatalf("stale plan wrote state: %v", err)
	}
	if got := readFileString(t, filepath.Join(home, ".agents", "skills", "guide")); got != "concurrent change\n" {
		t.Fatalf("stale plan changed concurrent content: %q", got)
	}
}

// TestRealPackCatalogListAndShowPreserveArgoteEngramMattyPublicContracts keeps
// catalog identity, inventory, and descriptions observable without effects.
func TestPackShowRejectsUnknownPack(t *testing.T) {
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, testsupport.PortableAllSurfaces("show-known"))
	_, err := executeCommand(t, NewRootCommand(fixture.options), "show", "mobile")
	if err == nil || !strings.Contains(err.Error(), "unknown capability pack") {
		t.Fatalf("error = %v", err)
	}
}

func TestPackStatusRendersBaselineWithoutSideEffects(t *testing.T) {
	portable := testsupport.SkillVariants("status-cedar")
	rich := testsupport.SkillVariants("status-orbit")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, portable, rich)
	runner := fixture.options.Runner.(*fakeRunner)
	beforeHome := snapshotTree(t, fixture.home)
	beforeBundle := snapshotTree(t, fixture.catalogRoot)

	overview, err := executeCommand(t, NewRootCommand(fixture.options), "status")
	if err != nil {
		t.Fatalf("status failed: %v\n%s", err, overview)
	}
	lines := strings.Split(strings.TrimSpace(overview), "\n")
	if len(lines) == 0 || !reflect.DeepEqual(strings.Fields(lines[0]), []string{"PACK", "CATALOG", "SURFACE", "SCOPE", "INTENT", "CONFIGURED", "AUTHORIZED", "USABLE", "ACTION"}) {
		t.Fatalf("status header is not semantic:\n%s", overview)
	}
	wantRows := expectedPackSurfaceRows(t, fixture.catalogRoot)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) != 9 || fields[3] != "global" {
			t.Fatalf("malformed status row %q", line)
		}
		key := fields[0] + "/" + fields[2]
		if !wantRows[key] {
			t.Fatalf("unexpected or duplicate status row %q", line)
		}
		delete(wantRows, key)
		if fields[1] != "-" || fields[4] != "inactive" || fields[5] != "false" || !isReadinessValue(fields[6]) || !isReadinessValue(fields[7]) || fields[8] != "none" {
			t.Fatalf("status row changed semantics: %q", line)
		}
	}
	if len(wantRows) != 0 {
		t.Fatalf("status omitted Pack/surface rows: %#v\n%s", wantRows, overview)
	}

	detail, err := executeCommand(t, NewRootCommand(fixture.options), "status", portable.Manifest().ID, "--surface", "agents")
	if err != nil {
		t.Fatalf("targeted status failed: %v\n%s", err, detail)
	}
	for _, want := range []string{
		portable.Manifest().ID + " " + portable.CurrentVersion() + " on agents", "Intent: inactive", "Resources: 0 selected", "Receipt ownership: 0 projected paths", "Drift: 0 projections",
		"Readiness: configured=false, authorized=unknown, usable=unknown",
		"Projections: 0 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged", "Blockers: none", "Pending human actions: none",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("detail missing %q:\n%s", want, detail)
		}
	}
	if len(runner.calls) != 0 {
		t.Fatalf("external calls = %v", runner.calls)
	}
	if got := snapshotTree(t, fixture.home); got != beforeHome {
		t.Fatalf("HOME changed\nbefore:\n%s\nafter:\n%s", beforeHome, got)
	}
	if got := snapshotTree(t, fixture.catalogRoot); got != beforeBundle {
		t.Fatal("bundle changed during status")
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".packy", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("state file exists: %v", err)
	}
}

func isReadinessValue(value string) bool {
	return value == "true" || value == "false" || value == "unknown"
}

func TestPackStatusJSONOverviewAndTargetedAbsenceAreStable(t *testing.T) {
	portable := testsupport.SkillVariants("json-status-cedar")
	rich := testsupport.SkillVariants("json-status-orbit")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, portable, rich)
	overview, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var all capabilitypack.JSONStatusOverviewReport
	if err := json.Unmarshal([]byte(overview), &all); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, overview)
	}
	wantRows := expectedPackSurfaceRows(t, fixture.catalogRoot)
	if all.SchemaVersion != 15 || all.Report != "pack-status-overview" || len(all.Entries) != len(wantRows) {
		t.Fatalf("report=%#v", all)
	}
	detailFields := []string{"evidence", "contract", "resource_selections", "projection_details"}
	var rawOverview struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal([]byte(overview), &rawOverview); err != nil {
		t.Fatal(err)
	}
	for _, entry := range rawOverview.Entries {
		for _, field := range detailFields {
			if _, ok := entry[field]; ok {
				t.Fatalf("overview entry carries %s:\n%s", field, overview)
			}
		}
	}
	for i, entry := range all.Entries {
		if hasProjectionIntegrity(entry.Conditions) {
			t.Fatalf("overview entry carries projection-integrity conditions: %#v", entry.Conditions)
		}
		if i > 0 && (all.Entries[i-1].Pack > entry.Pack || all.Entries[i-1].Pack == entry.Pack && all.Entries[i-1].Surface > entry.Surface) {
			t.Fatalf("entries not sorted: %#v", all.Entries)
		}
		key := entry.Pack + "/" + string(entry.Surface)
		if !wantRows[key] {
			t.Fatalf("unexpected or duplicate JSON status entry: %#v", entry)
		}
		delete(wantRows, key)
	}
	if len(wantRows) != 0 {
		t.Fatalf("JSON status omitted Pack/surface entries: %#v", wantRows)
	}
	detail, err := executeCommand(t, NewRootCommand(fixture.options), "status", portable.Manifest().ID, "--surface", "agents", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var report capabilitypack.JSONStatusReport
	if err := json.Unmarshal([]byte(detail), &report); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	var rawDetail struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal([]byte(detail), &rawDetail); err != nil || len(rawDetail.Entries) != 1 {
		t.Fatalf("invalid targeted JSON: %v\n%s", err, detail)
	}
	for _, field := range detailFields {
		if _, ok := rawDetail.Entries[0][field]; !ok {
			t.Fatalf("targeted entry lacks %s:\n%s", field, detail)
		}
	}
	entry := report.Entries[0]
	if report.Report != "pack-status" || entry.Intent.State != "absent" || entry.Intent.Active != nil || entry.Readiness.Authorized != capabilitypack.ReadinessUnknown || entry.Readiness.Usable != capabilitypack.ReadinessUnknown || entry.Blockers == nil || entry.Evidence == nil || entry.PendingHumanActions == nil {
		t.Fatalf("absence contract: %#v", entry)
	}
	if !hasProjectionIntegrity(entry.Conditions) {
		t.Fatalf("targeted entry lacks projection-integrity conditions: %#v", entry.Conditions)
	}
	if strings.Contains(detail, "Intent:") {
		t.Fatalf("human output mixed into JSON: %s", detail)
	}
}

func TestPackStatusJSONOverviewOmitsActivePackEvidenceAndProjectionIntegrity(t *testing.T) {
	pack := testsupport.SkillVariants("json-status-active")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts := fixture.options
	outside := t.TempDir()
	opts.Getwd = func() (string, error) { return outside, nil }
	if out, err := executeCommand(t, NewRootCommand(opts), "activate", pack.ID(), "--surface", "agents"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}

	overview, err := executeCommand(t, NewRootCommand(opts), "status", "--surface", "agents", "--json")
	if err != nil {
		t.Fatalf("overview: %v\n%s", err, overview)
	}
	var all capabilitypack.JSONStatusOverviewReport
	if err := json.Unmarshal([]byte(overview), &all); err != nil || len(all.Entries) != 1 || len(all.Entries[0].Resources) == 0 {
		t.Fatalf("overview: %v\n%s", err, overview)
	}
	var rawOverview struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal([]byte(overview), &rawOverview); err != nil {
		t.Fatal(err)
	}
	if _, ok := rawOverview.Entries[0]["evidence"]; ok || hasProjectionIntegrity(all.Entries[0].Conditions) {
		t.Fatalf("overview entry carries evidence or projection-integrity conditions:\n%s", overview)
	}
	for _, resource := range all.Entries[0].Resources {
		if hasProjectionIntegrity(resource.Conditions) {
			t.Fatalf("overview resource %s carries projection-integrity conditions:\n%s", resource.Resource, overview)
		}
	}

	detail, err := executeCommand(t, NewRootCommand(opts), "status", pack.ID(), "--surface", "agents", "--json")
	if err != nil {
		t.Fatalf("targeted: %v\n%s", err, detail)
	}
	var report capabilitypack.JSONStatusReport
	if err := json.Unmarshal([]byte(detail), &report); err != nil || len(report.Entries) != 1 {
		t.Fatalf("targeted: %v\n%s", err, detail)
	}
	entry := report.Entries[0]
	if len(entry.Evidence) == 0 || !hasProjectionIntegrity(entry.Conditions) || !slices.ContainsFunc(entry.Resources, func(resource capabilitypack.JSONResourceStatus) bool {
		return hasProjectionIntegrity(resource.Conditions)
	}) {
		t.Fatalf("targeted entry lost evidence or projection-integrity conditions:\n%s", detail)
	}
}

func hasProjectionIntegrity(conditions []capabilitypack.ReadinessCondition) bool {
	return slices.ContainsFunc(conditions, func(condition capabilitypack.ReadinessCondition) bool {
		return condition.Type == capabilitypack.ConditionProjectionIntegrity
	})
}

func expectedPackSurfaceRows(t *testing.T, catalogRoot string) map[string]bool {
	t.Helper()
	catalog, err := capabilitypack.Discover(context.Background(), catalogRoot)
	if err != nil {
		t.Fatal(err)
	}
	packs, err := catalog.ListCurrent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows := make(map[string]bool)
	for _, pack := range packs {
		for _, surface := range pack.Surfaces {
			rows[pack.ID+"/"+string(surface)] = true
		}
	}
	return rows
}

func TestPackStatusJSONRequireEmitsDocumentBeforeGateError(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("json-status-gate")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, packID := fixture.options, pack.Manifest().ID
	out, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--require", "usable", "--json")
	if err == nil || !strings.Contains(err.Error(), "not freshly observed usable") {
		t.Fatalf("gate error=%v", err)
	}
	var report capabilitypack.JSONStatusReport
	if json.Unmarshal([]byte(out), &report) != nil || len(report.Entries) != 1 || report.Error == nil || report.Error.Code != failurecode.RequirementUnmet || report.Error.Message != err.Error() {
		t.Fatalf("unmet gate report lacks error requirement_unmet: %s", out)
	}
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	assertStructuredOutput(t, root, "pack-status.schema.json", out)
	opts.SurfaceAdapters = alwaysUsableAdapters(t, opts)
	if activation, activateErr := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents"); activateErr != nil {
		t.Fatalf("activate: %v\n%s", activateErr, activation)
	}
	out, err = executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--require", "usable", "--json")
	report = capabilitypack.JSONStatusReport{}
	if err != nil || json.Unmarshal([]byte(out), &report) != nil || report.Entries[0].Readiness.Usable != capabilitypack.ReadinessTrue || report.Error != nil {
		t.Fatalf("successful JSON gate: err=%v\n%s", err, out)
	}
}

func TestPackStatusRequiresCompleteTarget(t *testing.T) {
	pack := testsupport.SkillVariants("status-target")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	opts, packID := fixture.options, pack.Manifest().ID

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "--surface", "vscode"}, "unsupported CLI surface"},
		{[]string{"status", packID, "--surface", "vscode"}, "unsupported CLI surface"},
		{[]string{"status", "missing", "--surface", "agents"}, "unknown capability pack"},
	} {
		_, err := executeCommand(t, NewRootCommand(opts), tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v error = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestPackStatusWithoutSurfaceReportsActiveSurfaces(t *testing.T) {
	pack := testsupport.SkillVariants("status-any-surface")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts, packID := fixture.options, pack.Manifest().ID

	out, err := executeCommand(t, NewRootCommand(opts), "status", packID)
	if err != nil || out != packID+" is not installed or active on any surface\n" {
		t.Fatalf("inactive status: err=%v\n%s", err, out)
	}
	if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents"); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	out, err = executeCommand(t, NewRootCommand(opts), "status", packID)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(lines) != 2 || !strings.HasPrefix(lines[0], "PACK") || !strings.Contains(lines[1], packID) || !strings.Contains(lines[1], " agents ") {
		t.Fatalf("active status: err=%v\n%s", err, out)
	}
	structured, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--json")
	var report struct {
		Report  string `json:"report"`
		Entries []struct {
			Surface string `json:"surface"`
		} `json:"entries"`
	}
	if err != nil || json.Unmarshal([]byte(structured), &report) != nil || report.Report != "pack-status-overview" || len(report.Entries) != 1 || report.Entries[0].Surface != "agents" {
		t.Fatalf("active JSON status: err=%v\n%s", err, structured)
	}
}

func TestPackStatusRequireUsableIsIndependentNonInteractiveGate(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.SkillVariants("status-noninteractive")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
	opts.SurfaceAdapters = alwaysUsableAdapters(t, opts)
	if _, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--require", "usable"); err == nil || !strings.Contains(err.Error(), "not freshly observed usable") {
		t.Fatalf("inactive gate error=%v", err)
	}
	if terminal.calls != 0 || exists(filepath.Join(home, ".packy", "packs.json")) {
		t.Fatal("failed status gate prompted or persisted")
	}
	if _, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents"); err != nil {
		t.Fatal(err)
	}
	prompts := terminal.calls
	before := snapshotTree(t, home)
	out, err := executeCommand(t, NewRootCommand(opts), "status", packID, "--surface", "agents", "--require", "usable")
	if err != nil || !strings.Contains(out, "configured=true, authorized=true, usable=true") {
		t.Fatalf("gate err=%v\n%s", err, out)
	}
	if terminal.calls != prompts || snapshotTree(t, home) != before {
		t.Fatal("successful status gate prompted or mutated files")
	}
	for _, args := range [][]string{{"status", "--require", "usable"}, {"status", packID, "--surface", "agents", "--require", "authorized"}} {
		if _, err := executeCommand(t, NewRootCommand(opts), args...); err == nil || !strings.Contains(err.Error(), "valid only") {
			t.Fatalf("%v error=%v", args, err)
		}
	}
}

func TestPackActivatePackyAndFreshStatusAgreeRuntimeUsabilityIsPending(t *testing.T) {
	for _, surface := range []string{"agents"} {
		t.Run(surface, func(t *testing.T) {
			terminal := &fakeTerminal{interactive: true, approve: true}
			pack := testsupport.SkillVariants("pending-" + surface)
			fixture := newSyntheticCLIFixture(t, terminal, pack)
			out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.Manifest().ID, "--surface", surface, "--verbose")
			if err != nil {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			for _, want := range []string{"Readiness: configured=true, authorized=unknown, usable=unknown", "Pending evidence:"} {
				if !strings.Contains(out, want) {
					t.Fatalf("activate output missing %q:\n%s", want, out)
				}
			}
			status, err := executeCommand(t, NewRootCommand(fixture.options), "status", pack.Manifest().ID, "--surface", surface, "--require", "usable")
			if err == nil || !strings.Contains(status, "Readiness: configured=true, authorized=unknown, usable=unknown") {
				t.Fatalf("usable gate: err=%v\n%s", err, status)
			}
		})
	}
}

func TestPackDeactivateDryRunApplyAndInactiveNoOpOnBothSurfaces(t *testing.T) {
	for _, surface := range []string{"agents"} {
		t.Run(surface, func(t *testing.T) {
			terminal := &fakeTerminal{interactive: true, approve: true}
			pack := testsupport.SkillVariants("deactivate-" + surface)
			fixture := newSyntheticCLIFixture(t, terminal, pack)
			opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
			if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", surface); err != nil {
				t.Fatalf("seed: %v\n%s", err, out)
			}
			before := snapshotTree(t, home)
			prompts := terminal.calls
			out, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", surface, "--dry-run", "--verbose")
			if err != nil {
				t.Fatalf("dry-run: %v\n%s", err, out)
			}
			for _, want := range []string{"Deactivation dry-run plan plan-", "Active version: " + pack.CurrentVersion(), "Intent revision:", "Phase: destructive-cleanup"} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
			if terminal.calls != prompts || snapshotTree(t, home) != before {
				t.Fatal("deactivation dry-run prompted or mutated HOME")
			}
			out, err = executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", surface)
			if err != nil || !strings.Contains(out, ": 1 projection removed\n") {
				t.Fatalf("apply: %v\n%s", err, out)
			}
			out, err = executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", surface)
			if err != nil || !strings.Contains(out, "; no changes") {
				t.Fatalf("no-op: %v\n%s", err, out)
			}
		})
	}
}

func TestPackDeactivateCancellationAndNonTTYHaveZeroEffects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		terminal *fakeTerminal
	}{{"cancel", &fakeTerminal{interactive: true, approve: false}}, {"non-tty", &fakeTerminal{interactive: false, approve: true}}} {
		t.Run(tc.name, func(t *testing.T) {
			seed := &fakeTerminal{interactive: true, approve: true}
			pack := testsupport.SkillVariants("deactivate-" + tc.name)
			fixture := newSyntheticCLIFixture(t, seed, pack)
			opts, home, packID := fixture.options, fixture.home, pack.Manifest().ID
			if out, err := executeCommand(t, NewRootCommand(opts), "activate", packID, "--surface", "agents"); err != nil {
				t.Fatalf("seed: %v\n%s", err, out)
			}
			opts.Terminal = tc.terminal
			before := snapshotTree(t, home)
			_, err := executeCommand(t, NewRootCommand(opts), "deactivate", packID, "--surface", "agents")
			if err == nil {
				t.Fatal("unsafe deactivation succeeded")
			}
			if snapshotTree(t, home) != before {
				t.Fatal("cancel/non-TTY deactivation caused effects")
			}
			if tc.name == "cancel" && (len(tc.terminal.prompts) != 1 || !strings.Contains(tc.terminal.prompts[0], "destructive-cleanup")) {
				t.Fatalf("prompts=%v", tc.terminal.prompts)
			}
		})
	}
}
