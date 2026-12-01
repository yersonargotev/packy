package cli

import (
	"strings"
	"testing"
	"time"
)

func TestIssue1063StatusJSONReportsFreshnessAtTheInjectedClock(t *testing.T) {
	fixture, packID, _ := newIssue1054Fixture(t)
	fixture.options.Clock = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	out := issue1054Run(t, fixture, "status", packID, "--surface", "agents", "--json")
	injected := strings.Count(out, `"observed_at":"2026-12-01T00:00:00Z"`)
	if injected == 0 || injected != strings.Count(out, `"observed_at":`) {
		t.Fatalf("status --json freshness ignores the injected clock:\n%s", out)
	}
}
