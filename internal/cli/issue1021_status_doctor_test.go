package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue1021StatusSurfaceFiltersGlobalOverview(t *testing.T) {
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, testsupport.PortableAllSurfaces("overview-cedar"), testsupport.PortableAllSurfaces("overview-orbit"))
	wantRows := map[string]bool{}
	for key := range expectedPackSurfaceRows(t, fixture.catalogRoot) {
		if strings.HasSuffix(key, "/claude") {
			wantRows[key] = true
		}
	}
	if len(wantRows) == 0 {
		t.Fatal("fixture has no claude rows")
	}

	encoded, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--surface", "claude", "--json")
	if err != nil {
		t.Fatalf("status --surface claude --json: %v\n%s", err, encoded)
	}
	var report capabilitypack.JSONStatusReport
	if err := json.Unmarshal([]byte(encoded), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, encoded)
	}
	if report.Report != "pack-status-overview" || len(report.Entries) != len(wantRows) {
		t.Fatalf("filtered overview = %#v", report)
	}
	for _, entry := range report.Entries {
		if !wantRows[entry.Pack+"/"+string(entry.Surface)] {
			t.Fatalf("unexpected overview entry: %#v", entry)
		}
	}

	human, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--surface", "claude")
	if err != nil {
		t.Fatalf("status --surface claude: %v\n%s", err, human)
	}
	lines := strings.Split(strings.TrimSpace(human), "\n")
	if len(lines) != len(wantRows)+1 || !strings.HasPrefix(lines[0], "PACK") {
		t.Fatalf("filtered overview text:\n%s", human)
	}
	for _, line := range lines[1:] {
		if fields := strings.Fields(line); len(fields) < 3 || fields[2] != "claude" {
			t.Fatalf("overview row is not a claude row: %q\n%s", line, human)
		}
	}
}
