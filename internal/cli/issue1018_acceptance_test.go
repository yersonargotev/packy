package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/platform/githubfake"
)

const issue1018WeakerTrust = "access-controlled trusts GitHub access to a private repository in place of build provenance, a weaker trust level.\n"

// TestIssue1018 checks that lifecycle previews and Pack inspection disclose
// the source catalog and its trust policy without asking for more consent.
func TestIssue1018(t *testing.T) {
	transport := builtIssue929Transport(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	issue929Dists.root = t.TempDir()
	issue929Dists.built.Clear()
	fixtures := t.TempDir()
	publishIssue929Portable(t, transport, fixtures, issue929OfficialCatalog, strings.Repeat("a", 40), githubfake.Pack{ID: "fixture", Version: "1.0.0"})
	publishIssue929Portable(t, transport, fixtures, issue929Private, issue929PrivateSnapshot, githubfake.Pack{ID: "team", Version: "1.0.0"})
	if err := githubfake.WriteRepository(fixtures, issue929Private, githubfake.Repository{Token: issue929PrivateToken}); err != nil {
		t.Fatal(err)
	}
	environment := startIssue929GitHub(t, fixtures)
	withToken := issue929Setenv(environment, "GH_TOKEN="+issue929PrivateToken)
	for _, args := range [][]string{{"catalog", "refresh"}, issue929AddPrivate} {
		if out, err := runIssue929(t, transport, withToken, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	project, outside := t.TempDir(), t.TempDir()
	writeTestGitWorktree(t, project)
	run := func(t *testing.T, directory string, args ...string) string {
		t.Helper()
		out, err := runIssue929At(t, transport, environment, directory, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	disclosed := func(t *testing.T, args []string, out, repository, trust string) {
		t.Helper()
		line := "Catalog: " + repository + " (" + trust + ")\n"
		if !strings.Contains(out, line) {
			t.Fatalf("%v does not disclose %q:\n%s", args, line, out)
		}
		if weaker := strings.Contains(out, line+issue1018WeakerTrust); weaker != (trust == "access-controlled") {
			t.Fatalf("%v weaker-trust note shown = %v for %s:\n%s", args, weaker, trust, out)
		}
	}
	structured := func(t *testing.T, args []string, out, report string, schemaVersion int, repository, trust string) {
		t.Helper()
		var document struct {
			SchemaVersion int    `json:"schema_version"`
			Report        string `json:"report"`
			Catalog       struct {
				Repository string `json:"repository"`
				Trust      string `json:"trust"`
			} `json:"catalog"`
		}
		if err := json.NewDecoder(strings.NewReader(out)).Decode(&document); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if document.SchemaVersion != schemaVersion || document.Report != report || document.Catalog.Repository != repository || document.Catalog.Trust != trust {
			t.Fatalf("%v = %+v, want %s v%d from %s (%s)", args, document, report, schemaVersion, repository, trust)
		}
		first := strings.SplitN(strings.TrimSpace(out), "\n", 2)[0]
		var err error
		switch report {
		case "project-install-preview":
			err = validateProjectStructuredOutput(t, root, "project-preview.schema.json", first)
		case "pack-show":
			err = validateStructuredOutput(t, root, "pack-show.schema.json", []byte(first))
		default:
			err = validateStructuredOutput(t, root, "pack-lifecycle.schema.json", []byte(first))
		}
		if err != nil {
			t.Fatalf("%v schema: %v\n%s", args, err, first)
		}
	}
	for _, source := range []struct{ pack, repository, trust string }{
		{"team", issue929Private, "access-controlled"},
		{"fixture", issue929OfficialCatalog, "attested"},
	} {
		t.Run(source.trust, func(t *testing.T) {
			for _, check := range []struct {
				directory, report string
				schemaVersion     int
				args              []string
			}{
				{outside, "pack-lifecycle-preview", 17, []string{"activate", source.pack, "--surface", "agents", "--dry-run"}},
				{project, "project-install-preview", 6, []string{"install", source.pack, "--surface", "agents", "--dry-run"}},
				{outside, "pack-show", 8, []string{"show", source.pack}},
			} {
				disclosed(t, check.args, run(t, check.directory, check.args...), source.repository, source.trust)
				args := append(append([]string{}, check.args...), "--json")
				structured(t, args, run(t, check.directory, args...), check.report, check.schemaVersion, source.repository, source.trust)
			}
		})
	}

	search := []string{"search", "team", "--surface", "agents"}
	if out := run(t, outside, search...); !strings.Contains(out, "team:team  "+issue929Private+" (access-controlled)") || !strings.Contains(out, "\n"+issue1018WeakerTrust) {
		t.Fatalf("%v does not mark the access-controlled catalog:\n%s", search, out)
	}
	if out := run(t, outside, "search", "fixture", "--surface", "agents"); !strings.Contains(out, "fixture:fixture  "+issue929OfficialCatalog+"  ") {
		t.Fatalf("search marks the attested catalog:\n%s", out)
	}

	// Trust is disclosure, not a consent kind: --yes applies without a terminal.
	run(t, outside, "activate", "team", "--surface", "agents", "--yes")
	run(t, project, "install", "team", "--surface", "agents", "--yes")
	publishIssue929Portable(t, transport, fixtures, issue929Private, strings.Repeat("d", 40), githubfake.Pack{ID: "team", Version: "2.0.0"})
	if out, err := runIssue929(t, transport, withToken, "catalog", "refresh", issue929Private); err != nil {
		t.Fatalf("catalog refresh: %v\n%s", err, out)
	}
	update := func(directory, report string, schemaVersion int, args ...string) {
		disclosed(t, args, run(t, directory, args...), issue929Private, "access-controlled")
		structured(t, args, run(t, directory, append(args, "--json")...), report, schemaVersion, issue929Private, "access-controlled")
	}
	update(outside, "pack-lifecycle-preview", 17, "update", "team", "--surface", "agents", "--dry-run")
	// The project update would otherwise conflict with the global 1.0.0 skill.
	run(t, outside, "update", "team", "--surface", "agents", "--yes")
	update(project, "project-install-preview", 6, "update", "team", "--surface", "agents", "--project", "--dry-run")
}
