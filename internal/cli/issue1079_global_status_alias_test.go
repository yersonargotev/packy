package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue1079GlobalStatusResolvesActivationAliases(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		for _, userSkill := range []bool{false, true} {
			name := surface + "/alias-only"
			if userSkill {
				name = surface + "/user-skill-collision"
			}
			t.Run(name, func(t *testing.T) {
				pack := testsupport.CapabilityRich("issue1079-" + surface)
				fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
				packID := pack.Manifest().ID
				run := func(args ...string) (int, string) {
					var stdout, stderr bytes.Buffer
					status := Execute(context.Background(), fixture.options, args, &stdout, &stderr)
					return status, stdout.String() + stderr.String()
				}
				mustRun := func(args ...string) string {
					t.Helper()
					status, out := run(args...)
					if status != 0 {
						t.Fatalf("%v: status=%d\n%s", args, status, out)
					}
					return out
				}
				skills := filepath.Join(fixture.home, "."+surface, "skills")
				userDir := filepath.Join(skills, "helper")
				if userSkill {
					if err := os.MkdirAll(userDir, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(userDir, "SKILL.md"), []byte("---\nname: helper\ndescription: User-owned skill.\n---\n\nUser workflow.\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				mustRun("activate", packID, "--surface", surface, "--resource", "skill:helper", "--alias", "skill:helper=issue1079-helper", "--yes")
				if _, err := os.Stat(filepath.Join(skills, "issue1079-helper", "SKILL.md")); err != nil {
					t.Fatalf("aliased projection: %v", err)
				}

				out := mustRun("status", packID, "--surface", surface, "--json")
				var report capabilitypack.JSONStatusReport
				if err := json.Unmarshal([]byte(out), &report); err != nil {
					t.Fatal(err)
				}
				if len(report.Entries) != 1 {
					t.Fatalf("entries: %s", out)
				}
				entry := report.Entries[0]
				if entry.Readiness.Configured != "true" || entry.Projections.Verified == 0 || entry.Projections.Missing+entry.Projections.Unmanaged+entry.Projections.Drifted+entry.Projections.Ambiguous != 0 {
					t.Fatalf("aliased projection is not verified and configured:\n%s", out)
				}
				for _, blocker := range entry.Blockers {
					if strings.Contains(blocker, "skill:helper") {
						t.Fatalf("alias produced blocker %q:\n%s", blocker, out)
					}
				}
				if len(entry.ProjectionDetails) != 1 {
					t.Fatalf("projection details:\n%s", out)
				}
				detail := entry.ProjectionDetails[0]
				if detail.ID != "skill:issue1079-helper" || detail.Target != "<host-path>/issue1079-helper" || detail.Owner != "packy" || detail.Health != capabilitypack.ProjectionVerified {
					t.Fatalf("status did not observe the aliased projection: %#v", detail)
				}

				text := strings.Split(mustRun("status", packID, "--surface", surface), "\n")
				for _, want := range []string{"Readiness: configured=true, authorized=unknown, usable=unknown", "Blockers: none"} {
					if !slices.Contains(text, want) {
						t.Fatalf("text status missing %q:\n%s", want, strings.Join(text, "\n"))
					}
				}

				overview := mustRun("status", "--json")
				var all capabilitypack.JSONStatusOverviewReport
				if err := json.Unmarshal([]byte(overview), &all); err != nil {
					t.Fatal(err)
				}
				found := false
				for _, value := range all.Entries {
					if value.Pack == packID && string(value.Surface) == surface {
						found = true
						if value.Readiness != entry.Readiness || value.Projections != entry.Projections {
							t.Fatalf("overview disagrees with Pack status:\n%s\n%s", overview, out)
						}
					}
				}
				if !found {
					t.Fatalf("overview omitted %s on %s:\n%s", packID, surface, overview)
				}

				mustRun("check", packID, "--surface", surface, "--result", "positive")
				usable := mustRun("status", packID, "--surface", surface, "--require", "usable", "--json")
				var required capabilitypack.JSONStatusReport
				if err := json.Unmarshal([]byte(usable), &required); err != nil {
					t.Fatal(err)
				}
				if required.Requirement == nil || required.Requirement.Readiness != "usable" || !required.Requirement.Satisfied {
					t.Fatalf("status --require usable:\n%s", usable)
				}
				if userSkill {
					data, err := os.ReadFile(filepath.Join(userDir, "SKILL.md"))
					if err != nil || !strings.Contains(string(data), "User workflow.") {
						t.Fatalf("user skill changed: %v %q", err, data)
					}
				}
			})
		}
	}
}
