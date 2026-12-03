package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func packyInitOptions(t *testing.T) (app.Options, *catalogSourceFixture, string) {
	t.Helper()
	pack := testsupport.SkillVariants("init-fixture")
	commit := strings.Repeat("a", 40)
	source := &catalogSourceFixture{release: catalogReleaseFixture(t, commit, pack)}
	opts := newSyntheticCLIFixture(t, &fakeTerminal{}, pack).options
	opts.CatalogRoot = ""
	opts.CatalogSource = source
	return opts, source, commit
}

func TestPackyInitKeepsAVerifiedSelectionOffline(t *testing.T) {
	opts, source, commit := packyInitOptions(t)
	stdout, stderr, status := runIssue985(t, opts, "init")
	if status != 0 || stderr != "" || stdout != "Packy is ready: selected official Catalog Snapshot "+commit+"\n" {
		t.Fatalf("first init: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	source.err = errors.New("init contacted the catalog Source")
	stdout, stderr, status = runIssue985(t, opts, "init")
	if want := "Packy is ready: official Catalog Snapshot " + commit + "; no changes (run packy catalog refresh to update)\n"; status != 0 || stderr != "" || stdout != want {
		t.Fatalf("second init: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	stdout, stderr, status = runIssue985(t, opts, "init", "--json")
	if status != 0 || stderr != "" {
		t.Fatalf("init --json: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	if document := issue985Document(t, stdout, "packy-init.schema.json"); document != `{"schema_version":1,"report":"packy-init","repository":"yersonargotev/packy-catalog","result":"unchanged","snapshot_id":"`+commit+`"}` {
		t.Fatalf("packy-init = %s", document)
	}
	if source.calls != 1 {
		t.Fatalf("catalog Source calls = %d, want only the first init", source.calls)
	}
}

func TestPackyInitJSONReportsTheFirstSelection(t *testing.T) {
	opts, _, commit := packyInitOptions(t)
	stdout, stderr, status := runIssue985(t, opts, "init", "--json")
	if status != 0 || stderr != "" {
		t.Fatalf("init --json: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
	if document := issue985Document(t, stdout, "packy-init.schema.json"); document != `{"schema_version":1,"report":"packy-init","repository":"yersonargotev/packy-catalog","result":"selected","snapshot_id":"`+commit+`"}` {
		t.Fatalf("packy-init = %s", document)
	}
}

func TestPackyInitFailuresAreCoded(t *testing.T) {
	for name, test := range map[string]struct {
		err  error
		code failurecode.Code
	}{
		"rate limited": {failurecode.Wrap(failurecode.GitHubRateLimited, errors.New("GitHub returned 403 Forbidden; the GitHub API rate limit is exhausted, so try again later")), failurecode.GitHubRateLimited},
		"unreachable":  {errors.New("dial tcp: connection refused"), failurecode.CatalogAcquisitionFailed},
	} {
		t.Run(name, func(t *testing.T) {
			opts, source, _ := packyInitOptions(t)
			source.err = test.err
			assertFailureReport(t, failureTrigger{options: func(*testing.T) app.Options { return opts }, args: []string{"init"}, report: "command-failure", schema: "command-failure.schema.json", code: test.code}, "init")
		})
	}
}
