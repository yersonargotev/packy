package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

// issue984BlockedActivation activates a Pack whose Claude target is owned by
// foreign content, so the plan carries an ownership blocker.
func issue984BlockedActivation(t *testing.T, extra ...string) map[string]any {
	t.Helper()
	pack := testsupport.CapabilityRich("issue984-blocked")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	resourceID := pack.OperationalResource()
	resource := syntheticResource(t, pack, resourceID.Kind, resourceID.ID)
	var targetName string
	for _, binding := range resource.Bindings {
		if binding.Surface == testsupport.SurfaceClaude {
			targetName = binding.Name
			break
		}
	}
	if targetName == "" {
		t.Fatalf("synthetic resource %s has no Claude binding", resourceID.String())
	}
	foreignTarget := filepath.Join(fixture.home, ".claude", "skills", targetName)
	if err := os.MkdirAll(foreignTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreignTarget, "FOREIGN.md"), []byte("foreign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"activate", pack.ID(), "--surface", "claude", "--resource", resourceID.String(), "--json"}, extra...)
	out, err := executeCommand(t, NewRootCommand(fixture.options), args...)
	if err == nil {
		t.Fatalf("blocked activation unexpectedly succeeded\n%s", out)
	}
	documents := strings.Split(strings.TrimSpace(out), "\n")
	last := documents[len(documents)-1]
	var failure map[string]any
	if err := json.Unmarshal([]byte(last), &failure); err != nil {
		t.Fatalf("invalid failure JSON: %v\n%s", err, last)
	}
	if failure["report"] != "pack-lifecycle-failure" {
		t.Fatalf("report = %v", failure["report"])
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range documents {
		if err := validateStructuredOutput(t, root, "pack-lifecycle.schema.json", []byte(document)); err != nil {
			t.Fatalf("blocked report does not validate: %v", err)
		}
	}
	return failure
}

func TestIssue984BlockedLifecycleFailureSerializesSnakeCaseBlockers(t *testing.T) {
	failure := issue984BlockedActivation(t, "--dry-run")
	plan, _ := failure["plan"].(map[string]any)
	blockers, _ := plan["blockers"].([]any)
	if len(blockers) == 0 {
		t.Fatal("blocked plan has no blockers")
	}
	blocker, _ := blockers[0].(map[string]any)
	keys := make([]string, 0, len(blocker))
	for key := range blocker {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if want := []string{"detail", "kind", "remediation", "remediation_command", "subject"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("blocker keys = %v, want %v", keys, want)
	}
	if remediation, _ := blocker["remediation"].(string); remediation == "" {
		t.Fatalf("blocker has no remediation: %v", blocker)
	}
	if got := failure["schema_version"]; got != float64(16) {
		t.Fatalf("schema_version = %v, want 16", got)
	}
}

func TestIssue984BlockedLifecycleFailureReportsRequestedDryRun(t *testing.T) {
	for name, want := range map[string]bool{"dry run": true, "apply": false} {
		t.Run(name, func(t *testing.T) {
			var extra []string
			if want {
				extra = []string{"--dry-run"}
			}
			plan, _ := issue984BlockedActivation(t, extra...)["plan"].(map[string]any)
			if got := plan["dry_run"]; got != want {
				t.Fatalf("plan.dry_run = %v, want %v", got, want)
			}
		})
	}
}

func TestIssue984ProjectLifecycleFailureNamesUnknownPack(t *testing.T) {
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	pack := testsupport.PortableAllSurfaces("issue984-known")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	resource := syntheticResource(t, pack, "instruction", "guidance")
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", pack.ID(), "--surface", "agents", "--resource", resource.Kind+":"+resource.ID, "--yes"); err != nil {
		t.Fatalf("install known Pack: %v\n%s", err, out)
	}
	for name, args := range map[string][]string{
		"install": {"install", "nonexistent", "--surface", "agents", "--json"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := executeCommand(t, NewRootCommand(fixture.options), args...)
			if err == nil {
				t.Fatalf("unknown Pack unexpectedly succeeded\n%s", out)
			}
			if strings.Contains(out+err.Error(), "<redacted>") || !strings.Contains(err.Error(), "nonexistent") || !strings.Contains(out, "nonexistent") {
				t.Fatalf("error does not name the Pack: err=%v\n%s", err, out)
			}
		})
	}
}

func TestIssue984ProjectLifecycleFailureKeepsAliasValuesRedacted(t *testing.T) {
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	pack := testsupport.PortableAllSurfaces("issue984-alias")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	const secret = "TOKEN=issue984-secret"
	out, err := executeCommand(t, NewRootCommand(fixture.options), "install", pack.ID(), "--surface", "agents", "--alias", secret, "--json")
	if err == nil {
		t.Fatalf("invalid alias unexpectedly succeeded\n%s", out)
	}
	if strings.Contains(out+err.Error(), "issue984-secret") || !strings.Contains(err.Error(), "<redacted>") {
		t.Fatalf("alias value leaked or was not redacted: err=%v\n%s", err, out)
	}
}
