package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

var updateLifecycleGoldens = flag.Bool("update-lifecycle-goldens", false, "rewrite internal/cli/testdata/lifecycle-text goldens")

var goldenHash = regexp.MustCompile(`\b[0-9a-f]{12}(?:[0-9a-f]{52})?\b`)

func normalizeLifecycleGolden(out string) string {
	seen := map[string]string{}
	return goldenHash.ReplaceAllStringFunc(out, func(value string) string {
		if _, ok := seen[value]; !ok {
			seen[value] = fmt.Sprintf("<hash-%d>", len(seen)+1)
		}
		return seen[value]
	})
}

func TestLifecycleVerboseTextMatchesGoldens(t *testing.T) {
	pack := testsupport.SkillVariants("golden")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	opts := fixture.options
	observedAt := time.Date(2026, time.August, 11, 3, 30, 0, 0, time.UTC)
	opts.Clock = func() time.Time { return observedAt }
	id := pack.Manifest().ID
	for _, step := range []struct {
		golden string
		args   []string
	}{
		{"activate-preview", []string{"activate", id, "--surface", "agents", "--dry-run"}},
		{"project-install-preview", []string{"install", id, "--surface", "agents", "--dry-run"}},
		{"activate-apply", []string{"activate", id, "--surface", "agents", "--yes"}},
		{"status", []string{"status", id, "--surface", "agents"}},
		{"deactivate-preview", []string{"deactivate", id, "--surface", "agents", "--dry-run"}},
		{"project-install-apply", []string{"install", id, "--surface", "agents", "--yes"}},
		{"project-update-preview", []string{"update", id, "--surface", "agents", "--project", "--dry-run"}},
		{"project-uninstall-preview", []string{"uninstall", id, "--surface", "agents", "--dry-run"}},
		{"project-status-verbose", []string{"status", id, "--surface", "agents", "--project"}},
		{"project-status-verbose", []string{"status", "--project"}},
	} {
		out, err := executeCommand(t, NewRootCommand(opts), append(step.args, "--verbose")...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", step.args, err, out)
		}
		assertLifecycleGolden(t, step.golden, normalizeLifecycleGolden(out))
	}
	out, err := executeCommand(t, NewRootCommand(opts), "status", id, "--surface", "agents", "--project")
	if err != nil {
		t.Fatalf("project status: %v\n%s", err, out)
	}
	assertLifecycleGolden(t, "project-status", normalizeLifecycleGolden(out))
	out, err = executeCommand(t, NewRootCommand(opts), "status", "--project")
	if err != nil {
		t.Fatalf("project status of every Pack: %v\n%s", err, out)
	}
	assertLifecycleGolden(t, "project-status", normalizeLifecycleGolden(out))
}

func assertLifecycleGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "lifecycle-text", name+".golden")
	if *updateLifecycleGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	if got != string(want) {
		t.Fatalf("%s differs from %s\ngot:\n%s\nwant:\n%s", name, path, got, want)
	}
}
