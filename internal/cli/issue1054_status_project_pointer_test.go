package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func newIssue1054Fixture(t *testing.T) (syntheticCLIFixture, string, string) {
	t.Helper()
	pack := testsupport.SkillVariants("pointer")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: false}, pack)
	project, err := fixture.options.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return fixture, pack.Manifest().ID, project
}

func issue1054Run(t *testing.T, fixture syntheticCLIFixture, args ...string) string {
	t.Helper()
	out, err := executeCommand(t, NewRootCommand(fixture.options), args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func TestIssue1054GlobalStatusPointsToTheProjectInstallation(t *testing.T) {
	fixture, packID, project := newIssue1054Fixture(t)
	issue1054Run(t, fixture, "install", packID, "--surface", "agents", "--yes")
	want := "\nProject installation: installed in <project-root>; see packy status " + packID + " --surface agents --project\n"
	for _, args := range [][]string{
		{"status", packID, "--surface", "agents"},
		{"status", packID, "--surface", "agents", "--verbose"},
	} {
		out := issue1054Run(t, fixture, args...)
		if !strings.Contains(out, want) {
			t.Fatalf("%v does not point to the Project installation:\n%s", args, out)
		}
		if strings.Contains(out, filepath.Base(project)) {
			t.Fatalf("%v prints the project path:\n%s", args, out)
		}
	}
}

func TestIssue1054NoPointerWithoutAMatchingReceipt(t *testing.T) {
	fixture, packID, project := newIssue1054Fixture(t)
	assertNoPointer := func(label string) {
		t.Helper()
		if out := issue1054Run(t, fixture, "status", packID, "--surface", "agents"); strings.Contains(out, "Project installation:") {
			t.Fatalf("%s shows a Project installation line:\n%s", label, out)
		}
	}
	assertNoPointer("project without a lock")

	issue1054Run(t, fixture, "install", packID, "--surface", "claude", "--yes")
	assertNoPointer("receipt for another surface")
	if out := issue1054Run(t, fixture, "status", packID, "--surface", "claude"); !strings.Contains(out, "Project installation:") {
		t.Fatalf("receipt surface has no pointer:\n%s", out)
	}

	if err := os.WriteFile(filepath.Join(project, "packy.lock.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoPointer("unreadable lock")

	outside := t.TempDir()
	fixture.options.Getwd = func() (string, error) { return outside, nil }
	assertNoPointer("outside a Git project")
}

func TestIssue1054StatusJSONIgnoresTheProjectInstallation(t *testing.T) {
	fixture, packID, project := newIssue1054Fixture(t)
	fixture.options.Clock = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	issue1054Run(t, fixture, "install", packID, "--surface", "agents", "--yes")
	withReceipt := issue1054Run(t, fixture, "status", packID, "--surface", "agents", "--json")
	if err := os.Remove(filepath.Join(project, "packy.lock.json")); err != nil {
		t.Fatal(err)
	}
	if withoutReceipt := issue1054Run(t, fixture, "status", packID, "--surface", "agents", "--json"); withReceipt != withoutReceipt {
		t.Fatalf("status --json depends on the Project installation:\nwith receipt    %s\nwithout receipt %s", withReceipt, withoutReceipt)
	}
}
