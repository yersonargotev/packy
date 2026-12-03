package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/setuphealth"
)

// failureTrigger is one failing command line run with --json and the Failure
// Report its last stdout document must be.
type failureTrigger struct {
	options func(*testing.T) app.Options
	args    []string
	report  string
	schema  string
	project bool             // validate against the project schema generations
	code    failurecode.Code // empty when the report carries no error object
}

// issue976DomainFailures maps every command that defines --json to a domain
// failure. A nil trigger marks a command without a reachable domain error, and
// issue976Unreachable says why.
func issue976DomainFailures(t *testing.T) map[string]*failureTrigger {
	pack := testsupport.PortableAllSurfaces("issue976")
	catalog := func(t *testing.T) app.Options { return newSyntheticCLIFixture(t, &fakeTerminal{}, pack).options }
	failingHealth := func(t *testing.T) app.Options {
		opts := bareOptions(t)
		opts.SetupHealthDiagnose = func() (setuphealth.Report, error) {
			return setuphealth.Report{SchemaVersion: 3, Kind: "doctor", Checks: []setuphealth.Check{{Name: "packy-core", Severity: setuphealth.Fail, Detail: "Packy core is unavailable"}}, Summary: setuphealth.Summary{Status: "failures", Failures: 1}}, nil
		}
		return opts
	}
	brokenRegistration := func(t *testing.T) app.Options {
		opts := bareOptions(t)
		registration := filepath.Join(catalogstore.DefaultDataRoot(opts.Env.Getenv("HOME")), "catalog", "v2", "acme", "packs", "registration.json")
		if err := os.MkdirAll(filepath.Dir(registration), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(registration, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		return opts
	}
	outsideGit := func(t *testing.T) app.Options {
		opts := catalog(t)
		directory := t.TempDir()
		opts.Getwd = func() (string, error) { return directory, nil }
		return opts
	}
	offlineInit := func(t *testing.T) app.Options {
		opts := bareOptions(t)
		opts.CatalogSource = &catalogSourceFixture{err: errors.New("catalog Source is offline")}
		return opts
	}
	scratch := t.TempDir()
	return map[string]*failureTrigger{
		"version":          nil,
		"init":             {options: offlineInit, args: []string{"init"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.CatalogAcquisitionFailed},
		"doctor":           {options: failingHealth, args: []string{"doctor"}, report: "doctor", schema: "doctor.schema.json"},
		"audit":            {options: failingHealth, args: []string{"audit"}, report: "packy-audit", schema: "pack-audit.schema.json"},
		"list":             {options: bareOptions, args: []string{"list"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.CatalogUnavailable},
		"show":             {options: catalog, args: []string{"show", "nonexistent"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnknownPack},
		"search":           {options: catalog, args: []string{"search", "guide", "--surface", "opencode"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnsupportedSurface},
		"status":           {options: catalog, args: []string{"status", "nonexistent", "--surface", "agents"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnknownPack},
		"install":          {options: catalog, args: []string{"install", "nonexistent", "--surface", "agents"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.UnknownPack},
		"uninstall":        {options: outsideGit, args: []string{"uninstall", "issue976"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.ProjectUnavailable},
		"activate":         {options: catalog, args: []string{"activate", "nonexistent", "--surface", "agents"}, report: "pack-lifecycle-failure", schema: "pack-lifecycle.schema.json", code: failurecode.UnknownPack},
		"update":           {options: catalog, args: []string{"update", "issue976", "--surface", "agents"}, report: "pack-lifecycle-failure", schema: "pack-lifecycle.schema.json", code: failurecode.NotInstalled},
		"deactivate":       {options: catalog, args: []string{"deactivate", "nonexistent", "--surface", "agents"}, report: "pack-lifecycle-failure", schema: "pack-lifecycle.schema.json", code: failurecode.UnknownPack},
		"verify":           {options: catalog, args: []string{"verify"}, report: "project-verification", schema: "project-verification.schema.json", project: true, code: failurecode.ProjectContractAbsent},
		"get skill":        {options: bareOptions, args: []string{"get", "skill", "issue976:guide", "--surface", "agents"}, report: "skill-access", schema: "skill-access.schema.json", code: failurecode.CatalogUnavailable},
		"export":           {options: bareOptions, args: []string{"export", "issue976", "--surface", "agents", "--output", filepath.Join(scratch, "issue976-export")}, report: "plugin-export", schema: "plugin-export.schema.json", code: failurecode.CatalogUnavailable},
		"check":            {options: catalog, args: []string{"check", "nonexistent", "--surface", "agents", "--dry-run"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnknownPack},
		"catalog add":      {options: bareOptions, args: []string{"catalog", "add", "not-a-repository"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.InvalidArguments},
		"catalog remove":   {options: bareOptions, args: []string{"catalog", "remove", "acme/packs"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnknownCatalog},
		"catalog list":     {options: brokenRegistration, args: []string{"catalog", "list"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.CatalogRegistrationFailed},
		"catalog refresh":  {options: bareOptions, args: []string{"catalog", "refresh", "acme/packs"}, report: "catalog-refresh", schema: "catalog-refresh.schema.json"},
		"catalog validate": {options: bareOptions, args: []string{"catalog", "validate", "--project", filepath.Join(scratch, "issue976-absent")}, report: "catalog-validation", schema: "catalog-validation.schema.json", code: failurecode.ValidationFailed},
		"catalog build":    {options: bareOptions, args: []string{"catalog", "build", "--project", filepath.Join(scratch, "issue976-absent")}, report: "catalog-build", schema: "catalog-build.schema.json", code: failurecode.ValidationFailed},
		"catalog publish":  {options: bareOptions, args: []string{"catalog", "publish"}, report: "catalog-publication", schema: "catalog-publication.schema.json", code: failurecode.InvalidArguments},
	}
}

var issue976Unreachable = map[string]string{
	"version": "version reports only the identity embedded at build time",
}

func bareOptions(t *testing.T) app.Options {
	t.Helper()
	home := t.TempDir()
	project := t.TempDir()
	return app.Options{
		Env:      app.MapEnv{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "PATH": ""},
		Getwd:    func() (string, error) { return project, nil },
		Runner:   &fakeRunner{},
		Terminal: &fakeTerminal{},
	}
}

func jsonCommandPaths(root *cobra.Command) []string {
	var paths []string
	var visit func(*cobra.Command)
	visit = func(command *cobra.Command) {
		if command.Flags().Lookup("json") != nil {
			paths = append(paths, commandPath("", command))
		}
		for _, child := range command.Commands() {
			visit(child)
		}
	}
	visit(root)
	sort.Strings(paths)
	return paths
}

func TestIssue976EveryJSONCommandFailsWithOneFailureReport(t *testing.T) {
	failures := issue976DomainFailures(t)
	paths := jsonCommandPaths(NewRootCommand(bareOptions(t)))
	for _, path := range paths {
		if _, ok := failures[path]; !ok {
			t.Errorf("command %q defines --json but has no Failure Report case", path)
		}
	}
	for path, trigger := range failures {
		if !slices.Contains(paths, path) {
			t.Errorf("Failure Report case %q names no command that defines --json", path)
		}
		if trigger == nil && issue976Unreachable[path] == "" {
			t.Errorf("command %q has no domain failure and no reason it is unreachable", path)
		}
	}
	for _, path := range paths {
		trigger, ok := failures[path]
		if !ok {
			continue
		}
		t.Run(path+"/usage", func(t *testing.T) {
			args := append(strings.Fields(path), "--issue976-unknown")
			assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, path)
		})
		if trigger != nil {
			t.Run(path+"/domain", func(t *testing.T) { assertFailureReport(t, *trigger, path) })
		}
	}
}

func TestIssue976NamedFailureReports(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("issue976")
	catalog := func(t *testing.T) app.Options { return newSyntheticCLIFixture(t, &fakeTerminal{}, pack).options }
	assertFailureReport(t, failureTrigger{options: catalog, args: []string{"status", "nonexistent", "--surface", "agents"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnknownPack}, "status")
	assertFailureReport(t, failureTrigger{options: catalog, args: []string{"search"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.InvalidArguments}, "search")
	assertFailureReport(t, failureTrigger{options: catalog, args: []string{"check", "matty", "--surface", "agents"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, "check")
	outsideGit := func(t *testing.T) app.Options {
		opts := catalog(t)
		directory := t.TempDir()
		opts.Getwd = func() (string, error) { return directory, nil }
		return opts
	}
	assertFailureReport(t, failureTrigger{options: outsideGit, args: []string{"install", "nonexistent", "--surface", "agents"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.ProjectUnavailable}, "install")
	assertFailureReport(t, failureTrigger{options: outsideGit, args: []string{"check", "issue976", "--surface", "agents", "--project", "--dry-run"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.ProjectUnavailable}, "check")
	inUninstalledProject := func(t *testing.T) app.Options {
		opts := catalog(t)
		project := filepath.Join(t.TempDir(), "project")
		if err := os.MkdirAll(project, 0o700); err != nil {
			t.Fatal(err)
		}
		writeTestGitWorktree(t, project)
		opts.Getwd = func() (string, error) { return project, nil }
		return opts
	}
	assertFailureReport(t, failureTrigger{options: inUninstalledProject, args: []string{"activate", "issue976", "--surface", "agents", "--project"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.NotInstalled}, "activate")
	inInstalledProject := func(t *testing.T) app.Options {
		opts := inUninstalledProject(t)
		if out, err := executeCommand(t, NewRootCommand(opts), "install", "issue976", "--surface", "agents", "--yes"); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		return opts
	}
	assertFailureReport(t, failureTrigger{options: inInstalledProject, args: []string{"status", "issue976", "--surface", "agents", "--project", "--require", "usable"}, report: "project-status", schema: "project-status.schema.json", project: true, code: failurecode.RequirementUnmet}, "status")
	unknown := assertFailureReport(t, failureTrigger{options: inUninstalledProject, args: []string{"install", "issue976", "--surface", "agents", "--resource", "skill:nope", "--yes"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true, code: failurecode.UnknownResource}, "install")
	if !strings.Contains(unknown, "packy show issue976") {
		t.Fatalf("unknown resource failure does not name packy show:\n%s", unknown)
	}
	assertFailureReport(t, failureTrigger{options: bareOptions, args: []string{"issue976-unknown"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, "")
}

func TestIssue976LifecycleFailuresBeforeAPlanUseTheirFamilyReport(t *testing.T) {
	for _, test := range []struct {
		args []string
		code failurecode.Code
	}{
		{[]string{"activate", "matty", "--surface", "bogus"}, failurecode.UnsupportedSurface},
		{[]string{"activate", "matty", "--surface", "agents"}, failurecode.CatalogUnavailable},
		{[]string{"update", "matty", "--surface", "bogus"}, failurecode.UnsupportedSurface},
		{[]string{"deactivate", "matty", "--surface", "agents"}, failurecode.CatalogUnavailable},
	} {
		last := assertFailureReport(t, failureTrigger{options: bareOptions, args: test.args, report: "pack-lifecycle-failure", schema: "pack-lifecycle.schema.json", code: test.code}, test.args[0])
		var failure struct {
			Stage             string `json:"stage"`
			ActionsExecuted   *int   `json:"actions_executed"`
			ApprovalRequested *bool  `json:"approval_requested"`
		}
		if err := json.Unmarshal([]byte(last), &failure); err != nil {
			t.Fatal(err)
		}
		if failure.Stage != "preview" || failure.ActionsExecuted == nil || *failure.ActionsExecuted != 0 || failure.ApprovalRequested == nil || *failure.ApprovalRequested {
			t.Fatalf("%v: failure without a plan = %s", test.args, last)
		}
	}
	for _, args := range [][]string{{"uninstall"}, {"activate", "matty", "--surface", "agents", "--project", "extra"}} {
		assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, args[0])
	}
	for _, args := range [][]string{{"status", "--surface", "bogus"}, {"status", "matty", "--surface", "bogus"}} {
		assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UnsupportedSurface}, args[0])
	}
}

func TestIssue976UnknownCommandBeforeAFlagIsReportedAsTheCommand(t *testing.T) {
	for _, test := range []struct {
		args    []string
		command string
		message string
	}{
		{[]string{"bogus", "--json"}, "", `unknown command "bogus" for "packy"`},
		{[]string{"bogus", "--foo", "--json"}, "", `unknown command "bogus" for "packy"`},
		{[]string{"catalog", "bogus", "--json"}, "catalog", `unknown command "bogus" for "packy catalog"`},
		{[]string{"get", "bogus", "--json"}, "get", `unknown command "bogus" for "packy get"`},
		{[]string{"--bogus", "--json"}, "", "unknown flag: --bogus"},
		{[]string{"catalog", "--bogus", "--json"}, "catalog", "unknown flag: --bogus"},
	} {
		var stdout, stderr bytes.Buffer
		if status := Execute(context.Background(), bareOptions(t), test.args, &stdout, &stderr); status != 1 || stderr.String() != test.message+"\n" {
			t.Fatalf("%v: status=%d stderr=%q", test.args, status, stderr.String())
		}
		want := commandFailureReport{SchemaVersion: 1, Report: "command-failure", Command: test.command, Error: failurecode.Error{Code: failurecode.UsageError, Message: test.message}}
		var got commandFailureReport
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || got != want {
			t.Fatalf("%v: report = %s, want %+v", test.args, stdout.String(), want)
		}
	}
	var stdout, stderr bytes.Buffer
	if status := Execute(context.Background(), bareOptions(t), []string{"bogus", "--foo"}, &stdout, &stderr); status != 1 || stdout.Len() != 0 || stderr.String() != "unknown command \"bogus\" for \"packy\"\n" {
		t.Fatalf("human unknown command: status=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestIssue976HumanFailureKeepsStdoutEmpty(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("issue976")
	opts := newSyntheticCLIFixture(t, &fakeTerminal{}, pack).options
	for _, args := range [][]string{{"status", "nonexistent", "--surface", "agents"}, {"status", "--issue976-unknown"}, {"catalog", "validate", "--project", filepath.Join(t.TempDir(), "absent"), "--json=false"}} {
		var stdout, stderr bytes.Buffer
		if status := Execute(context.Background(), opts, args, &stdout, &stderr); status != 1 || stdout.Len() != 0 || strings.Count(stderr.String(), "\n") != 1 {
			t.Fatalf("%v: status=%d stdout=%q stderr=%q", args, status, stdout.String(), stderr.String())
		}
	}
}

func TestIssue976JSONRequestReadsRawArguments(t *testing.T) {
	for _, test := range []struct {
		args []string
		want bool
	}{
		{[]string{"status", "--json"}, true},
		{[]string{"status", "--json=true"}, true},
		{[]string{"status", "--json=false"}, false},
		{[]string{"status", "--json", "--json=false"}, false},
		{[]string{"status", "--json", "--json=invalid"}, true},
		{[]string{"catalog", "candidate", "--", "list", "--json"}, false},
		{[]string{"status", "--jsonl"}, false},
	} {
		if got := jsonRequested(test.args); got != test.want {
			t.Errorf("jsonRequested(%v) = %v, want %v", test.args, got, test.want)
		}
	}
}

// assertFailureReport runs trigger with --json and checks that the command
// fails with one human-readable stderr diagnostic and that stdout ends with
// the expected Failure Report.
func assertFailureReport(t *testing.T, trigger failureTrigger, command string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := append(slices.Clone(trigger.args), "--json")
	if status := Execute(context.Background(), trigger.options(t), args, &stdout, &stderr); status != 1 || stderr.Len() == 0 {
		t.Fatalf("%v: status=%d stderr=%q stdout=%s", args, status, stderr.String(), stdout.String())
	}
	documents := jsonDocuments(t, stdout.String())
	if len(documents) != 1 {
		t.Fatalf("%v: stdout holds %d JSON documents:\n%s", args, len(documents), stdout.String())
	}
	last := documents[len(documents)-1]
	if trigger.project {
		err = validateProjectStructuredOutput(t, root, trigger.schema, last)
	} else {
		err = validateStructuredOutput(t, root, trigger.schema, []byte(last))
	}
	if err != nil {
		t.Fatalf("%v: %s: %v\n%s", args, trigger.schema, err, last)
	}
	var report struct {
		Report  string             `json:"report"`
		Command *string            `json:"command"`
		Error   *failurecode.Error `json:"error"`
	}
	if err := json.Unmarshal([]byte(last), &report); err != nil {
		t.Fatal(err)
	}
	if report.Report != trigger.report {
		t.Fatalf("%v: report = %q, want %q\n%s", args, report.Report, trigger.report, last)
	}
	if report.Command != nil && *report.Command != command {
		t.Fatalf("%v: command = %q, want %q", args, *report.Command, command)
	}
	if trigger.code == "" {
		if report.Error != nil {
			t.Fatalf("%v: unexpected error object %+v", args, report.Error)
		}
		return last
	}
	if report.Error == nil || report.Error.Code != trigger.code || report.Error.Message == "" {
		t.Fatalf("%v: error = %+v, want code %q\n%s", args, report.Error, trigger.code, last)
	}
	return last
}
