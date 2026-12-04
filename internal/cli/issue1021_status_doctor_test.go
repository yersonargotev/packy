package cli

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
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
	var report capabilitypack.JSONStatusOverviewReport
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

func TestIssue1021DoctorReportsMissingOfficialCatalogSnapshot(t *testing.T) {
	home := t.TempDir()
	opts := app.Options{Env: app.MapEnv{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "PATH": ""}}

	human, err := executeCommand(t, NewRootCommand(opts), "doctor")
	if !errors.Is(err, ErrDoctorUnhealthy) {
		t.Fatalf("doctor without a Catalog Snapshot: err=%v\n%s", err, human)
	}
	if !strings.Contains(human, "packy init") || strings.Contains(human, "SUMMARY status=healthy") {
		t.Fatalf("doctor without a Catalog Snapshot:\n%s", human)
	}

	encoded, err := executeCommand(t, NewRootCommand(opts), "doctor", "--json")
	if !errors.Is(err, ErrDoctorUnhealthy) {
		t.Fatalf("doctor --json without a Catalog Snapshot: err=%v\n%s", err, encoded)
	}
	var report setupHealthJSONReport
	if err := json.Unmarshal([]byte(encoded), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, encoded)
	}
	found := false
	for _, check := range report.Checks {
		found = found || check.Severity == "FAIL" && strings.Contains(check.Detail, "packy init")
	}
	if !found || report.Summary.Status == "healthy" {
		t.Fatalf("doctor JSON without a Catalog Snapshot = %+v", report)
	}
}

func TestIssue1021DoctorWithCatalogAndNoActivePackStaysHealthy(t *testing.T) {
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, testsupport.PortableAllSurfaces("doctor-catalog"))
	human, err := executeCommand(t, NewRootCommand(fixture.options), "doctor")
	if err != nil || !strings.Contains(human, "PASS packy-core") || !strings.Contains(human, "SUMMARY status=healthy passes=1 infos=0 warnings=0 failures=0") {
		t.Fatalf("doctor with a catalog: err=%v\n%s", err, human)
	}
}

func TestIssue1021ProjectStatusWithoutContractSaysSo(t *testing.T) {
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, testsupport.PortableAllSurfaces("project-none"))

	human, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--project")
	if err != nil {
		t.Fatalf("status --project without a contract: %v\n%s", err, human)
	}
	for _, want := range []string{"project_contract_absent: the project has no installed Pack contract", "Remediation: run packy install for a Pack and surface"} {
		if !strings.Contains(human, want) {
			t.Fatalf("status --project without a contract missing %q:\n%s", want, human)
		}
	}

	encoded, err := executeCommand(t, NewRootCommand(fixture.options), "status", "--project", "--json")
	if err != nil {
		t.Fatalf("status --project --json without a contract: %v\n%s", err, encoded)
	}
	var report capabilitypack.JSONProjectStatusReport
	if err := json.Unmarshal([]byte(encoded), &report); err != nil || report.Report != "project-status" || len(report.Packs) != 0 {
		t.Fatalf("project status JSON without a contract = %#v err=%v\n%s", report, err, encoded)
	}
}
