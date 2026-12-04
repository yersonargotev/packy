package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
)

const issue985Acme = "acme/packs"

type issue985Source map[string]catalogstore.Release

func (s issue985Source) Release(_ context.Context, registration catalogstore.Registration, _ string) (catalogstore.Release, error) {
	release, ok := s[registration.Repository.String()]
	if !ok {
		return catalogstore.Release{}, fmt.Errorf("catalog %s has no release", registration.Repository)
	}
	return release, nil
}

// issue985Catalogs serves the official catalog with Pack issue985-official and
// acme/packs with Pack issue985 in a sandboxed HOME.
func issue985Catalogs(t *testing.T) app.Options {
	t.Helper()
	opts := bareOptions(t)
	opts.Terminal = &fakeTerminal{interactive: true, approve: true}
	opts.CatalogSource = issue985Source{
		issue929OfficialCatalog: catalogReleaseFixture(t, strings.Repeat("a", 40), testsupport.PortableAllSurfaces("issue985-official")),
		issue985Acme:            catalogRepositoryReleaseFixture(t, issue985Acme, strings.Repeat("c", 40), testsupport.PortableAllSurfaces("issue985")),
	}
	return opts
}

func issue985WithAcme(t *testing.T) app.Options {
	t.Helper()
	opts := issue985Catalogs(t)
	if stdout, stderr, status := runIssue985(t, opts, "catalog", "add", issue985Acme); status != 0 {
		t.Fatalf("catalog add: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	return opts
}

func runIssue985(t *testing.T, opts app.Options, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = Execute(context.Background(), opts, args, &out, &errOut)
	return out.String(), errOut.String(), status
}

func issue985Document(t *testing.T, stdout, schema string) string {
	t.Helper()
	documents := jsonDocuments(t, stdout)
	if len(documents) != 1 {
		t.Fatalf("stdout holds %d JSON documents, want one:\n%s", len(documents), stdout)
	}
	assertStructuredOutput(t, filepath.Join("..", ".."), schema, documents[0])
	return documents[0]
}

func TestIssue985CatalogAddReportsItsCatalogListEntry(t *testing.T) {
	opts := issue985Catalogs(t)
	stdout, stderr, status := runIssue985(t, opts, "catalog", "add", issue985Acme, "--json")
	if status != 0 || stderr != "" {
		t.Fatalf("catalog add --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	var added struct {
		Catalog json.RawMessage `json:"catalog"`
	}
	if err := json.Unmarshal([]byte(issue985Document(t, stdout, "catalog-add.schema.json")), &added); err != nil {
		t.Fatal(err)
	}
	list, stderr, status := runIssue985(t, opts, "catalog", "list", "--json")
	if status != 0 {
		t.Fatalf("catalog list --json: status=%d stderr=%q", status, stderr)
	}
	var listed struct {
		Catalogs []json.RawMessage `json:"catalogs"`
	}
	if err := json.Unmarshal([]byte(list), &listed); err != nil {
		t.Fatal(err)
	}
	want := `{"repository":"acme/packs","official":false,"trust":"attested","workflow":".github/workflows/publish.yml","snapshot_id":"` + strings.Repeat("c", 40) + `"}`
	if len(listed.Catalogs) != 2 || !bytes.Equal(added.Catalog, listed.Catalogs[1]) || string(added.Catalog) != want {
		t.Fatalf("catalog-add catalog = %s, want the catalog list entry %s", added.Catalog, list)
	}

	stdout, stderr, status = runIssue985(t, issue985Catalogs(t), "catalog", "add", issue985Acme)
	if status != 0 || stderr != "" || stdout != "packy catalog add: registered acme/packs (attested by .github/workflows/publish.yml) and selected Catalog Snapshot "+strings.Repeat("c", 40)+"\n" {
		t.Fatalf("human catalog add: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

func TestIssue985CatalogAddFailuresAreCoded(t *testing.T) {
	for name, test := range map[string]struct {
		options func(*testing.T) app.Options
		args    []string
		code    failurecode.Code
	}{
		"malformed repository":        {issue985Catalogs, []string{"not-a-repository"}, failurecode.InvalidArguments},
		"unknown trust policy":        {issue985Catalogs, []string{issue985Acme, "--trust", "bogus"}, failurecode.InvalidArguments},
		"access-controlled workflow":  {issue985Catalogs, []string{issue985Acme, "--trust", "access-controlled", "--workflow", ".github/workflows/publish.yml"}, failurecode.InvalidArguments},
		"official catalog":            {issue985Catalogs, []string{issue929OfficialCatalog}, failurecode.CatalogRegistrationFailed},
		"already registered":          {issue985WithAcme, []string{issue985Acme}, failurecode.CatalogRegistrationFailed},
		"unavailable catalog release": {issue985Catalogs, []string{"other/packs"}, failurecode.CatalogRegistrationFailed},
	} {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"catalog", "add"}, test.args...)
			assertFailureReport(t, failureTrigger{options: test.options, args: args, report: "command-failure", schema: "command-failure.schema.json", code: test.code}, "catalog add")
		})
	}
}

func TestIssue985CatalogRemoveReportsTheRemovedRepository(t *testing.T) {
	stdout, stderr, status := runIssue985(t, issue985WithAcme(t), "catalog", "remove", issue985Acme, "--json")
	if status != 0 || stderr != "" {
		t.Fatalf("catalog remove --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "catalog-remove.schema.json"); document != `{"schema_version":1,"report":"catalog-remove","repository":"acme/packs"}` {
		t.Fatalf("catalog-remove = %s", document)
	}
	stdout, stderr, status = runIssue985(t, issue985WithAcme(t), "catalog", "remove", issue985Acme)
	if status != 0 || stderr != "" || stdout != "packy catalog remove: removed catalog acme/packs; its retained Catalog Snapshots stay on disk\n" {
		t.Fatalf("human catalog remove: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

func TestIssue985CatalogRemoveRefusalsAreCoded(t *testing.T) {
	inUse := func(t *testing.T) app.Options {
		opts := issue985WithAcme(t)
		if stdout, stderr, status := runIssue985(t, opts, "activate", "issue985", "--surface", "claude", "--yes"); status != 0 {
			t.Fatalf("activate: status=%d stdout=%s stderr=%q", status, stdout, stderr)
		}
		return opts
	}
	for name, test := range map[string]struct {
		options    func(*testing.T) app.Options
		repository string
		code       failurecode.Code
		message    string
	}{
		"in use":           {inUse, issue985Acme, failurecode.CatalogInUse, "catalog acme/packs is in use by installed Pack issue985 on claude; deactivate or uninstall it, then remove the catalog"},
		"official catalog": {issue985WithAcme, issue929OfficialCatalog, failurecode.InvalidArguments, "catalog yersonargotev/packy-catalog is built in and cannot be removed"},
		"malformed":        {issue985WithAcme, "not-a-repository", failurecode.InvalidArguments, `catalog repository "not-a-repository" is not a GitHub owner/repo`},
		"not registered":   {issue985WithAcme, "other/packs", failurecode.UnknownCatalog, "catalog other/packs is not registered"},
	} {
		t.Run(name, func(t *testing.T) {
			report := assertFailureReport(t, failureTrigger{options: test.options, args: []string{"catalog", "remove", test.repository}, report: "command-failure", schema: "command-failure.schema.json", code: test.code}, "catalog remove")
			var failure commandFailureReport
			if err := json.Unmarshal([]byte(report), &failure); err != nil || failure.Error.Message != test.message {
				t.Fatalf("failure report %s does not carry %q", report, test.message)
			}
			opts := test.options(t)
			registration := filepath.Join(catalogstore.DefaultDataRoot(opts.Env.Getenv("HOME")), "catalog", "v2", "acme", "packs", "registration.json")
			stdout, stderr, status := runIssue985(t, opts, "catalog", "remove", test.repository)
			if status != 1 || stdout != "" || stderr != test.message+"\n" {
				t.Fatalf("human refusal: status=%d stdout=%q stderr=%q", status, stdout, stderr)
			}
			if _, err := os.Stat(registration); err != nil {
				t.Fatalf("refused removal changed the registration: %v", err)
			}
		})
	}
}

func TestIssue1008CatalogRefreshRejectsAMalformedRepository(t *testing.T) {
	const message = `catalog repository "not-a-repository" is not a GitHub owner/repo`
	report := assertFailureReport(t, failureTrigger{options: issue985WithAcme, args: []string{"catalog", "refresh", "not-a-repository"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.InvalidArguments}, "catalog refresh")
	var failure commandFailureReport
	if err := json.Unmarshal([]byte(report), &failure); err != nil || failure.Error.Message != message {
		t.Fatalf("failure report %s does not carry %q", report, message)
	}
	stdout, stderr, status := runIssue985(t, issue985WithAcme(t), "catalog", "refresh", "not-a-repository")
	if status != 1 || stdout != "" || stderr != message+"\n" {
		t.Fatalf("human refusal: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

func TestIssue985CheckDryRunReportsTheControlledCheckPreview(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("issue985")
	terminal := &fakeTerminal{interactive: true, approve: true}
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	if stdout, stderr, status := runIssue985(t, opts, "install", "issue985", "--surface", "agents", "--resource", "instruction:guidance"); status != 0 {
		t.Fatalf("install: status=%d stdout=%s stderr=%q", status, stdout, stderr)
	}
	if stdout, stderr, status := runIssue985(t, opts, "activate", "issue985", "--surface", "claude", "--yes"); status != 0 {
		t.Fatalf("activate: status=%d stdout=%s stderr=%q", status, stdout, stderr)
	}
	terminal.calls = 0
	for _, test := range []struct {
		args  []string
		scope capabilitypack.ControlledCheckScope
	}{
		{[]string{"check", "issue985", "--surface", "claude", "--dry-run"}, capabilitypack.ControlledCheckGlobal},
		{[]string{"check", "issue985", "--surface", "agents", "--project", "--dry-run"}, capabilitypack.ControlledCheckProject},
	} {
		t.Run(string(test.scope), func(t *testing.T) {
			stdout, stderr, status := runIssue985(t, opts, append(test.args, "--json")...)
			if status != 0 || stderr != "" {
				t.Fatalf("%v --json: status=%d stderr=%q stdout=%s", test.args, status, stderr, stdout)
			}
			document := issue985Document(t, stdout, "controlled-check-preview.schema.json")
			var preview capabilitypack.ControlledCheckPreview
			if err := json.Unmarshal([]byte(document), &preview); err != nil {
				t.Fatal(err)
			}
			if preview.Report != "controlled-check-preview" || preview.Scope != test.scope || (preview.ProjectDigest != "") != (test.scope == capabilitypack.ControlledCheckProject) {
				t.Fatalf("preview = %s", document)
			}
			human, stderr, status := runIssue985(t, opts, test.args...)
			var want bytes.Buffer
			if err := renderControlledCheckPreview(&want, preview, true); err != nil {
				t.Fatal(err)
			}
			if status != 0 || stderr != "" || human != want.String() {
				t.Fatalf("human dry run: status=%d stderr=%q\n%s\nwant:\n%s", status, stderr, human, want.String())
			}
		})
	}
	if terminal.calls != 0 {
		t.Fatalf("check --dry-run asked for approval %d times", terminal.calls)
	}
	terminal.interactive = false
	for _, trigger := range []failureTrigger{
		{args: []string{"check", "issue985", "--surface", "claude", "--result", "positive"}, report: "command-failure", schema: "command-failure.schema.json"},
		{args: []string{"check", "issue985", "--surface", "agents", "--project", "--result", "negative"}, report: "project-lifecycle-failure", schema: "project-failure.schema.json", project: true},
	} {
		trigger.options, trigger.code = func(*testing.T) app.Options { return opts }, failurecode.UsageError
		report := assertFailureReport(t, trigger, "check")
		var failure commandFailureReport
		if err := json.Unmarshal([]byte(report), &failure); err != nil || failure.Error.Message != errControlledCheckInteractiveRequired.Message {
			t.Fatalf("%v --json without a terminal: failure report %s", trigger.args, report)
		}
		for _, args := range [][]string{trigger.args, append(slices.Clone(trigger.args), "--json")} {
			stdout, stderr, status := runIssue985(t, opts, args...)
			if status != 1 || strings.Contains(stdout+stderr, "Controlled runtime check") || strings.Count(strings.TrimSpace(stderr), "\n") != 0 || !strings.Contains(stderr, errControlledCheckInteractiveRequired.Message) {
				t.Fatalf("%v without a terminal must print only its diagnostic: status=%d\nstdout:\n%s\nstderr:\n%s", args, status, stdout, stderr)
			}
			if !slices.Contains(args, "--json") && stdout != "" {
				t.Fatalf("%v without a terminal wrote stdout:\n%s", args, stdout)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".packy", "controlled-checks.json")); !os.IsNotExist(err) || terminal.calls != 0 {
		t.Fatalf("check --result --json without a terminal recorded evidence or prompted %d times: %v", terminal.calls, err)
	}
}
