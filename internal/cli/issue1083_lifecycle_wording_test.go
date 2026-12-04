package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue1083LastLine(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	return lines[len(lines)-1]
}

func TestIssue1083SingleResourceResultLinesCountOneProjection(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	selection := []string{"--surface", "agents", "--resource", "skill:helper", "--yes"}

	out := issue990Run(t, fixture.options, append([]string{"activate", alpha.ID()}, selection...)...)
	if got, want := issue1083LastLine(t, out), "Activated alpha "+alpha.CurrentVersion()+" on agents: 1 projection verified"; got != want {
		t.Fatalf("activate result line = %q, want %q", got, want)
	}
	out = issue990Run(t, fixture.options, append([]string{"deactivate", alpha.ID()}, selection...)...)
	if got, want := issue1083LastLine(t, out), "Deactivated alpha "+alpha.CurrentVersion()+" on agents: 1 projection removed"; got != want {
		t.Fatalf("deactivate result line = %q, want %q", got, want)
	}
}

func TestIssue1083ProjectUninstallCountsRemovedProjections(t *testing.T) {
	pack := testsupport.CapabilityRich("removal")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	version := pack.CurrentVersion()

	installed := regexp.MustCompile("^Installed removal " + regexp.QuoteMeta(version) + " on claude in project: ([0-9]+) projections verified$")
	match := installed.FindStringSubmatch(issue1083LastLine(t, issue990Run(t, fixture.options, "install", pack.ID(), "--surface", "claude", "--yes")))
	if match == nil {
		t.Fatal("install did not end with a plural verified result line")
	}
	count, err := strconv.Atoi(match[1])
	if err != nil || count < 2 {
		t.Fatalf("installed projection count = %q, want at least 2", match[1])
	}
	out := issue990Run(t, fixture.options, "uninstall", pack.ID(), "--yes")
	if got, want := issue1083LastLine(t, out), "Uninstalled removal "+version+" in project: "+match[1]+" projections removed"; got != want {
		t.Fatalf("uninstall result line = %q, want %q", got, want)
	}
}

func TestIssue1083PreviewHeadersAreSentenceCase(t *testing.T) {
	p := installIssue975Project(t)
	header := func(args ...string) string {
		t.Helper()
		out := issue990Run(t, p.options, args...)
		for _, line := range strings.Split(out, "\n") {
			if strings.HasSuffix(line, " preview") || strings.HasSuffix(line, " dry-run") {
				return line
			}
		}
		t.Fatalf("%v printed no preview header:\n%s", args, out)
		return ""
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"uninstall", p.packID, "--surface", "agents", "--dry-run"}, "Project uninstall dry-run"},
		{[]string{"uninstall", p.packID, "--dry-run"}, "Complete project Pack uninstall dry-run"},
		{[]string{"update", p.packID, "--surface", "agents", "--project", "--dry-run", "--verbose"}, "Project update dry-run"},
		{[]string{"install", p.packID, "--surface", "claude", "--dry-run"}, "Project install dry-run"},
		{[]string{"check", p.packID, "--surface", "agents", "--project", "--dry-run"}, "Controlled runtime check dry-run"},
	} {
		if got := header(test.args...); got != test.want {
			t.Fatalf("%v header = %q, want %q", test.args, got, test.want)
		}
	}
}

func TestIssue1083ForcedProjectUpdateReportsHandEditedProjectionAsDrifted(t *testing.T) {
	p := installIssue975Project(t)
	p.driftSkill(t)
	update := []string{"update", p.packID, "--surface", "agents", "--project", "--force"}

	out := issue990Run(t, p.options, append(update, "--dry-run")...)
	if !strings.HasPrefix(out, "Project update dry-run\n") {
		t.Fatalf("forced update dry-run is not titled Project update dry-run:\n%s", out)
	}
	issue1082RequireLine(t, out, "Projection: skill:guide -> .agents/skills/guide mode=copy_tree observed=drifted")
	issue1082RequireLine(t, out, "Disposition: previewable")

	var report struct {
		Projections []struct {
			Resource      capabilitypack.ResourceIdentity `json:"resource"`
			ObservedState string                          `json:"observed_state"`
		} `json:"projections"`
	}
	if err := json.Unmarshal([]byte(issue990Run(t, p.options, append(update, "--dry-run", "--json")...)), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Projections) != 1 || report.Projections[0].Resource.String() != "skill:guide" || report.Projections[0].ObservedState != "drifted" {
		t.Fatalf("forced update preview projections = %+v, want skill:guide drifted", report.Projections)
	}

	issue990Run(t, p.options, append(update, "--yes")...)
	p.assertVerifyPasses(t)
}

func TestIssue1083GlobalOwnershipBlockersNameUnmanagedAndDriftedApart(t *testing.T) {
	type blocker struct{ Subject, Detail, Remediation string }
	blockers := func(t *testing.T, opts app.Options, args ...string) []blocker {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), append(args, "--dry-run", "--json")...)
		if err == nil {
			t.Fatalf("%v previewed without blockers:\n%s", args, out)
		}
		var failure struct {
			Plan struct {
				Blockers []blocker `json:"blockers"`
			} `json:"plan"`
		}
		if err := json.Unmarshal([]byte(out), &failure); err != nil {
			t.Fatalf("decode %v: %v\n%s", args, err, out)
		}
		return failure.Plan.Blockers
	}
	activate := []string{"activate", "alpha", "--surface", "agents", "--resource", "skill:helper"}
	newFixture := func(t *testing.T, packs ...testsupport.Fixture) (syntheticCLIFixture, string) {
		fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, packs...)
		return fixture, filepath.Join(fixture.home, ".agents", "skills", "helper")
	}
	writeSkill := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: helper\ndescription: Mine.\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("unmanaged", func(t *testing.T) {
		fixture, target := newFixture(t, testsupport.CapabilityRich("alpha"))
		writeSkill(t, target)
		want := blocker{
			Subject:     "skill:helper",
			Detail:      "projection is unmanaged; preserving existing agents content at " + target,
			Remediation: "keep the existing content and install skill:helper as alpha-helper: run `packy activate alpha --surface agents --resource skill:helper --alias skill:helper=alpha-helper`",
		}
		if got := blockers(t, fixture.options, activate...); len(got) != 1 || got[0] != want {
			t.Fatalf("unmanaged blockers = %+v, want [%+v]", got, want)
		}
	})
	t.Run("drifted", func(t *testing.T) {
		fixture, target := newFixture(t, testsupport.CapabilityRich("alpha"))
		issue990Run(t, fixture.options, append(activate, "--yes")...)
		writeSkill(t, target)
		want := blocker{
			Subject:     "skill:helper",
			Detail:      "projection is drifted from its installed Pack receipt; preserving existing agents content at " + target,
			Remediation: "run `packy update alpha --surface agents --force` to replace it with the Pack's content",
		}
		if got := blockers(t, fixture.options, activate...); len(got) != 1 || got[0] != want {
			t.Fatalf("drifted blockers = %+v, want [%+v]", got, want)
		}
	})
	otherPack := func(t *testing.T) (syntheticCLIFixture, string) {
		t.Helper()
		beta := testsupport.CapabilityRich("beta").WithExactCopyBytes("skill:helper", "SKILL.md", []byte("---\nname: helper\ndescription: Beta helper.\n---\n"))
		fixture, target := newFixture(t, beta, testsupport.CapabilityRich("alpha"))
		issue990Run(t, fixture.options, "activate", "beta", "--surface", "agents", "--resource", "skill:helper", "--yes")
		return fixture, target
	}
	t.Run("owned by another Pack", func(t *testing.T) {
		fixture, target := otherPack(t)
		want := blocker{
			Subject:     "skill:helper",
			Detail:      "projection is owned by Pack beta on agents; preserving existing agents content at " + target,
			Remediation: "keep the existing content and install skill:helper as alpha-helper: run `packy activate alpha --surface agents --resource skill:helper --alias skill:helper=alpha-helper`",
		}
		if got := blockers(t, fixture.options, activate...); len(got) != 1 || got[0] != want {
			t.Fatalf("other-Pack blockers = %+v, want [%+v]", got, want)
		}
	})
	t.Run("owned by another Pack without a free alias", func(t *testing.T) {
		fixture, target := otherPack(t)
		if err := os.MkdirAll(filepath.Join(filepath.Dir(target), "alpha-helper"), 0o755); err != nil {
			t.Fatal(err)
		}
		want := blocker{
			Subject:     "skill:helper",
			Detail:      "projection is owned by Pack beta on agents; preserving existing agents content at " + target,
			Remediation: "run `packy deactivate beta --surface agents` to release it, then activate again",
		}
		if got := blockers(t, fixture.options, activate...); len(got) != 1 || got[0] != want {
			t.Fatalf("other-Pack blockers without a free alias = %+v, want [%+v]", got, want)
		}
	})
}
