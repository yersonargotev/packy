package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue1056Actions(t *testing.T, opts app.Options) map[string]string {
	t.Helper()
	out, err := executeCommand(t, NewRootCommand(opts), "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	start := strings.Index(lines[0], "ACTION")
	if start < 0 {
		t.Fatalf("status table has no ACTION column:\n%s", out)
	}
	actions := map[string]string{}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		actions[fields[0]+"/"+fields[2]+"/"+fields[3]] = strings.TrimSpace(line[start:])
	}
	return actions
}

func TestIssue1056StatusActionNamesMissingExternalRequirements(t *testing.T) {
	one := testsupport.ExternalTool("needs-one")
	two := testsupport.ExternalTool("needs-two").WithExternalRequirements("engram", "fixture-browser")
	plain := testsupport.PortableAllSurfaces("needs-none")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, one, two, plain)

	before := issue1056Actions(t, fixture.options)
	for key, want := range map[string]string{"needs-one/agents/global": "needs engram", "needs-two/agents/global": "needs engram +1", "needs-none/agents/global": "none"} {
		if got := before[key]; got != want {
			t.Fatalf("ACTION for %s = %q, want %q\n%#v", key, got, want, before)
		}
	}

	root := one.OperationalResource()
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", one.ID(), "--surface", "agents", "--resource", root.Kind+":"+root.ID); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if got := issue1056Actions(t, fixture.options)["needs-one/agents/project"]; got != "needs engram" {
		t.Fatalf("project row ACTION = %q, want %q", got, "needs engram")
	}

	fixture.options.Runner.(*fakeRunner).path = map[string]string{"engram": filepath.Join(t.TempDir(), "engram")}
	after := issue1056Actions(t, fixture.options)
	for key, want := range map[string]string{"needs-one/agents/global": "none", "needs-two/agents/global": "needs fixture-browser", "needs-one/agents/project": "none"} {
		if got := after[key]; got != want {
			t.Fatalf("ACTION for %s once engram is available = %q, want %q\n%#v", key, got, want, after)
		}
	}
}
