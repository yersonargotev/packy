package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

type issue1053Row struct {
	pack, surface, scope, configured string
}

func issue1053StatusRows(t *testing.T, opts Options, args ...string) []issue1053Row {
	t.Helper()
	out, err := executeCommand(t, NewRootCommand(opts), append([]string{"status"}, args...)...)
	if err != nil {
		t.Fatalf("status %v: %v\n%s", args, err, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	header := lines[0]
	column := func(line, name string) string {
		start := strings.Index(header, name)
		if start < 0 {
			t.Fatalf("status table has no %s column:\n%s", name, out)
		}
		fields := strings.Fields(line[start:])
		if len(fields) == 0 {
			t.Fatalf("row has no %s value: %q\n%s", name, line, out)
		}
		return fields[0]
	}
	rows := make([]issue1053Row, 0, len(lines)-1)
	for _, line := range lines[1:] {
		rows = append(rows, issue1053Row{pack: column(line, "PACK"), surface: column(line, "SURFACE"), scope: column(line, "SCOPE"), configured: column(line, "CONFIGURED")})
	}
	return rows
}

func issue1053AssertOnlyGlobalRows(t *testing.T, rows []issue1053Row, want map[string]bool) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("status rows = %#v, want one global row for each of %v", rows, want)
	}
	for _, row := range rows {
		if row.scope != "global" || !want[row.pack+"/"+row.surface] {
			t.Fatalf("unexpected status row %#v", row)
		}
	}
}

func TestIssue1053StatusTableShowsProjectInstallations(t *testing.T) {
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, testsupport.PortableAllSurfaces("scope-cedar"), testsupport.PortableAllSurfaces("scope-orbit"))
	globalRows := expectedPackSurfaceRows(t, fixture.catalogRoot)

	outside := fixture.options
	outsideDirectory := t.TempDir()
	outside.Getwd = func() (string, error) { return outsideDirectory, nil }
	issue1053AssertOnlyGlobalRows(t, issue1053StatusRows(t, outside), globalRows)
	issue1053AssertOnlyGlobalRows(t, issue1053StatusRows(t, fixture.options), globalRows)

	before, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--json")
	if err != nil {
		t.Fatalf("status --json: %v\n%s", err, before)
	}
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", "scope-cedar", "--surface", "agents", "--yes"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}

	rows := issue1053StatusRows(t, fixture.options)
	issue1053AssertOnlyGlobalRows(t, rows[:len(globalRows)], globalRows)
	if project := rows[len(globalRows):]; len(project) != 1 || project[0] != (issue1053Row{pack: "scope-cedar", surface: "agents", scope: "project", configured: "true"}) {
		t.Fatalf("project rows = %#v", project)
	}
	if filtered := issue1053StatusRows(t, fixture.options, "--surface", "claude"); len(filtered) == 0 || filtered[len(filtered)-1].scope != "global" {
		t.Fatalf("status --surface claude kept the agents project row: %#v", filtered)
	}
	issue1053AssertOnlyGlobalRows(t, issue1053StatusRows(t, outside), globalRows)

	projectDirectory, _ := fixture.options.Getwd()
	if err := os.WriteFile(filepath.Join(projectDirectory, "packy.lock.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if broken, err := executeCommand(t, NewRootCommand(fixture.options), "status"); err != nil || !strings.Contains(broken, "Project installations unavailable: decode project lock") || !strings.Contains(broken, "scope-cedar  -        agents   global") {
		t.Fatalf("status with a broken project lock: err=%v\n%s", err, broken)
	}

	after, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--json")
	if err != nil {
		t.Fatalf("status --json after install: %v\n%s", err, after)
	}
	if after != before {
		t.Fatalf("status --json changed after a project install:\nbefore: %s\nafter: %s", before, after)
	}
}
