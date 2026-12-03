package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
)

func TestPackShowSummarizesSelectableResourcesByDefault(t *testing.T) {
	pack := testsupport.CapabilityRich("summary-show").WithSurfaces(testsupport.SurfaceClaude)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	output, err := executeCommand(t, NewRootCommand(fixture.options), "show", pack.ID())
	if err != nil {
		t.Fatal(err)
	}
	want := "summary-show 1.0.0\n" +
		"Description: Synthetic summary-show Pack fixture\n" +
		"Surfaces: claude\n" +
		"Resources (select with --resource):\n" +
		"  agent:reviewer  Synthetic reviewer agent\n" +
		"  instruction:guidance  Capability-rich synthetic guidance\n" +
		"  skill:helper  Synthetic copied-tree helper skill\n" +
		"  skill:workflow  Synthetic composite workflow\n" +
		"More: packy show summary-show --verbose for surface contracts, dependencies, and notices\n" +
		"Activate: packy activate summary-show --surface claude --resource skill:helper --yes (--dry-run instead of --yes previews)\n"
	if output != want {
		t.Fatalf("show summary =\n%s\nwant\n%s", output, want)
	}
	verbose, err := executeCommand(t, NewRootCommand(fixture.options), "show", pack.ID(), "--verbose")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(verbose, "Decision summary:") || !strings.Contains(verbose, "Surface contract: claude") {
		t.Fatalf("verbose show omitted the complete contract: %s", verbose)
	}
}

func TestPackShowRejectsVerboseWithJSON(t *testing.T) {
	pack := testsupport.CapabilityRich("verbose-json-show").WithSurfaces(testsupport.SurfaceClaude)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	options := func(*testing.T) Options { return fixture.options }
	report := assertFailureReport(t, failureTrigger{options: options, args: []string{"show", pack.ID(), "--verbose"}, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, "show")
	var failure commandFailureReport
	if err := json.Unmarshal([]byte(report), &failure); err != nil || failure.Error.Message != "--verbose is not accepted with --json; JSON already carries the complete evidence" {
		t.Fatalf("show --verbose --json failure: %v\n%s", err, report)
	}
}
