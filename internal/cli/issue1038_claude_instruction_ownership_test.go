package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

// Same-named shared Claude instruction bindings from two Packs are supported:
// each Pack owns only its own marked contribution in the shared CLAUDE.md.
func TestIssue1038SameNamedClaudeInstructionsKeepPackScopedOwnership(t *testing.T) {
	sameNameFirst, sameNameSecond := testsupport.CollisionPair("issue1038-alpha", "issue1038-beta")
	shapes := map[string][2]testsupport.Fixture{
		"same-binding-name": {sameNameFirst, sameNameSecond},
		"same-resource-id":  {testsupport.PortableAllSurfaces("issue1038-gamma"), testsupport.PortableAllSurfaces("issue1038-delta")},
	}
	for name, pair := range shapes {
		t.Run(name, func(t *testing.T) {
			first, second := pair[0], pair[1]
			host := newIssue1038Host(t, first, second)
			for _, pack := range pair {
				root := pack.OperationalResource()
				host.mustRun(t, "activate", pack.ID(), "--surface", "claude", "--resource", root.Kind+":"+root.ID, "--yes")
			}
			for _, pack := range pair {
				host.mustRun(t, "check", pack.ID(), "--surface", "claude", "--result", "positive")
			}
			for _, pack := range pair {
				host.requireUsableInstruction(t, pack)
				host.requireOneMarker(t, pack)
			}

			document := host.claudeInstructions(t)
			receipts := host.receiptProjections(t)
			root := first.OperationalResource()
			host.mustRun(t, "activate", first.ID(), "--surface", "claude", "--resource", root.Kind+":"+root.ID, "--yes")
			if got := host.claudeInstructions(t); got != document {
				t.Fatalf("re-activation changed CLAUDE.md\nbefore:\n%s\nafter:\n%s", document, got)
			}
			if got := host.receiptProjections(t); got != receipts {
				t.Fatalf("re-activation changed ownership records\nbefore: %s\nafter:  %s", receipts, got)
			}
			for _, pack := range pair {
				host.requireUsableInstruction(t, pack)
				host.requireOneMarker(t, pack)
			}

			marker := issue1038Marker(first)
			host.writeClaudeInstructions(t, strings.Replace(document, marker+"\n", marker+"\nHand-edited.\n", 1))
			if health := host.instructionHealth(t, first); health != "drifted" {
				t.Fatalf("hand-edited %s instruction health = %q, want drifted", first.ID(), health)
			}
			host.requireUsableInstruction(t, second)
			host.writeClaudeInstructions(t, document)
			for _, pack := range pair {
				host.requireUsableInstruction(t, pack)
			}

			host.mustRun(t, "deactivate", second.ID(), "--surface", "claude", "--yes")
			if got := host.claudeInstructions(t); strings.Contains(got, issue1038Marker(second)) {
				t.Fatalf("deactivation kept %s marker:\n%s", second.ID(), got)
			}
			host.requireOneMarker(t, first)
			host.requireUsableInstruction(t, first)
		})
	}
}

// Claude project installs reject a second Pack's instruction at install time
// instead of recording an ambiguous shared projection.
func TestIssue1038SameNamedClaudeProjectInstructionIsBlockedAtInstall(t *testing.T) {
	first, second := testsupport.CollisionPair("issue1038-project-alpha", "issue1038-project-beta")
	host := newIssue1038Host(t, first, second)
	project, err := host.options.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	install := func(pack testsupport.Fixture) (int, string) {
		root := pack.OperationalResource()
		return host.run(t, "install", pack.ID(), "--surface", "claude", "--resource", root.Kind+":"+root.ID, "--yes")
	}
	if status, out := install(first); status != 0 {
		t.Fatalf("install %s: status=%d\n%s", first.ID(), status, out)
	}
	before := snapshotTree(t, project)
	if status, out := install(second); status == 0 || !strings.Contains(out, "projection_collision") {
		t.Fatalf("install %s with a same-named instruction: status=%d\n%s", second.ID(), status, out)
	}
	if after := snapshotTree(t, project); after != before {
		t.Fatalf("blocked install mutated the project\nbefore:\n%s\nafter:\n%s", before, after)
	}
	host.mustRun(t, "check", first.ID(), "--surface", "claude", "--project", "--result", "positive")
	out := host.mustRun(t, "status", first.ID(), "--surface", "claude", "--project", "--require", "usable")
	if !strings.Contains(out, "configured=true, authorized=true, usable=true") || strings.Contains(out, "ambiguous") {
		t.Fatalf("project status:\n%s", out)
	}
}

type issue1038Host struct {
	options app.Options
	home    string
}

func newIssue1038Host(t *testing.T, packs ...testsupport.Fixture) issue1038Host {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, packs...)
	if fixture.options.SurfaceAdapters != nil || fixture.options.ClaudeAuthorization != nil {
		t.Fatal("issue 1038 tests require the production surface adapters")
	}
	return issue1038Host{options: fixture.options, home: fixture.home}
}

func (h issue1038Host) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status := Execute(context.Background(), h.options, args, &stdout, &stderr)
	return status, stdout.String() + stderr.String()
}

func (h issue1038Host) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	status, out := h.run(t, args...)
	if status != 0 {
		t.Fatalf("%v: status=%d\n%s", args, status, out)
	}
	return out
}

func (h issue1038Host) requireUsableInstruction(t *testing.T, pack testsupport.Fixture) {
	t.Helper()
	status, out := h.run(t, "status", pack.ID(), "--surface", "claude", "--require", "usable", "--json")
	if status != 0 {
		t.Fatalf("status %s --require usable: status=%d\n%s", pack.ID(), status, out)
	}
	if health := issue1038InstructionHealth(t, out); health != "verified" {
		t.Fatalf("%s instruction health = %q, want verified\n%s", pack.ID(), health, out)
	}
}

func (h issue1038Host) instructionHealth(t *testing.T, pack testsupport.Fixture) string {
	t.Helper()
	_, out := h.run(t, "status", pack.ID(), "--surface", "claude", "--json")
	return issue1038InstructionHealth(t, out)
}

func issue1038InstructionHealth(t *testing.T, out string) string {
	t.Helper()
	var report struct {
		Entries []struct {
			Projections []struct {
				ID     string `json:"id"`
				Health string `json:"health"`
			} `json:"projection_details"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Entries) != 1 {
		t.Fatalf("decode status report: %v\n%s", err, out)
	}
	health := []string{}
	for _, projection := range report.Entries[0].Projections {
		if strings.HasPrefix(projection.ID, "instruction:") {
			health = append(health, projection.Health)
		}
	}
	if len(health) != 1 {
		t.Fatalf("status reported %d instruction projections, want 1\n%s", len(health), out)
	}
	return health[0]
}

func issue1038Marker(pack testsupport.Fixture) string {
	return "<!-- contributor:pack:" + pack.ID() + ":" + pack.OperationalResource().ID + " -->"
}

func (h issue1038Host) requireOneMarker(t *testing.T, pack testsupport.Fixture) {
	t.Helper()
	if got := strings.Count(h.claudeInstructions(t), issue1038Marker(pack)); got != 1 {
		t.Fatalf("CLAUDE.md holds %d %s markers, want 1:\n%s", got, pack.ID(), h.claudeInstructions(t))
	}
}

func (h issue1038Host) claudeInstructions(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.home, ".claude", "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (h issue1038Host) writeClaudeInstructions(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, ".claude", "CLAUDE.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h issue1038Host) receiptProjections(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.home, ".packy", "packs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Receipts []struct {
			Pack struct {
				ID string `json:"id"`
			} `json:"pack"`
			Projections []json.RawMessage `json:"projections"`
		} `json:"receipts"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	records := []string{}
	for _, receipt := range document.Receipts {
		if len(receipt.Projections) != 1 {
			t.Fatalf("Pack %s has %d ownership records, want 1:\n%s", receipt.Pack.ID, len(receipt.Projections), data)
		}
		records = append(records, receipt.Pack.ID+"="+string(receipt.Projections[0]))
	}
	return strings.Join(records, "\n")
}
