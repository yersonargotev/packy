package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/platform/githubfake"
)

func TestIssue979(t *testing.T) {
	transport := builtIssue929Transport(t)
	issue929Dists.root = t.TempDir()
	issue929Dists.built.Clear()
	for _, scenario := range []struct {
		id  string
		run func(*testing.T, string)
	}{
		{"C1", testIssue979PrivateReleaseAttestationOnly},
		{"C2", testIssue979PublicReleaseAttestationOnly},
		{"C3", testIssue979PublicRepositoryWithoutCatalogRelease},
		{"C4", testIssue979MissingRepository},
	} {
		t.Run(scenario.id, func(t *testing.T) {
			t.Parallel()
			scenario.run(t, transport)
		})
	}
}

func testIssue979PrivateReleaseAttestationOnly(t *testing.T, transport string) {
	_, environment, _ := startIssue937(t, transport, githubfake.Repository{ReleaseAttestationOnly: true})
	withToken := issue929Setenv(environment, "GH_TOKEN="+issue937Token)
	want := "packy catalog add: catalog team/attested-packs has only GitHub's release attestation, not a build-provenance attestation from publication workflow .github/workflows/publish.yml\n" +
		"to trust GitHub access to the private repository instead, run `packy catalog add team/attested-packs --trust access-controlled`\n" +
		"cause: no catalog attestation verified: only GitHub's release attestation was found: fixture attestation for team/attested-packs names the release identity\n"
	if out := assertIssue929RefusedAdd(t, transport, withToken, []string{"catalog", "add", issue937Private}, want); out != want {
		t.Fatalf("catalog add = %q, want %q", out, want)
	}
	if message := issue979FailureMessage(t, transport, withToken, "catalog", "add", issue937Private, "--json"); message+"\n" != want {
		t.Fatalf("catalog add --json message = %q, want %q", message, want)
	}
	if out, err := runIssue929(t, transport, withToken, "catalog", "add", issue937Private, "--trust", "access-controlled"); err != nil || !strings.Contains(out, "registered team/attested-packs (access-controlled") {
		t.Fatalf("catalog add --trust access-controlled: %v\n%s", err, out)
	}
}

func testIssue979PublicReleaseAttestationOnly(t *testing.T, transport string) {
	fixtures := t.TempDir()
	environment := startIssue929Official(t, transport, fixtures)
	publishIssue929Fixture(t, transport, fixtures, issue929Acme, strings.Repeat("c", 40), githubfake.Pack{ID: "acme", Version: "1.0.0"})
	if err := githubfake.WriteRepository(fixtures, issue929Acme, githubfake.Repository{ReleaseAttestationOnly: true}); err != nil {
		t.Fatal(err)
	}
	want := "packy catalog add: catalog acme/packs publishes only GitHub's release attestation\n" +
		"an attested catalog needs a build-provenance attestation from its publication workflow .github/workflows/publish.yml\n" +
		"cause: no catalog attestation verified: only GitHub's release attestation was found: fixture attestation for acme/packs names the release identity\n"
	if out := assertIssue929RefusedRegistration(t, transport, environment, issue929Acme, want); out != want {
		t.Fatalf("catalog add = %q, want %q", out, want)
	}
	if message := issue979FailureMessage(t, transport, environment, "catalog", "add", issue929Acme, "--json"); message+"\n" != want {
		t.Fatalf("catalog add --json message = %q, want %q", message, want)
	}
}

func testIssue979PublicRepositoryWithoutCatalogRelease(t *testing.T, transport string) {
	const public = "acme/skills"
	fixtures, environment, requests := startIssue937(t, transport, githubfake.Repository{})
	if err := githubfake.WriteRepository(fixtures, public, githubfake.Repository{}); err != nil {
		t.Fatal(err)
	}
	want := "packy catalog add: read latest catalog release of acme/skills: GitHub returned 404 Not Found; the public repository acme/skills has no stable Catalog Snapshot release\n"
	for _, env := range [][]string{environment, issue929Setenv(environment, "GH_TOKEN="+issue937Token)} {
		if out := assertIssue929RefusedRegistration(t, transport, env, public, want); out != want {
			t.Fatalf("catalog add = %q, want %q", out, want)
		}
	}
	for _, request := range requests.all() {
		if request.authorized {
			t.Errorf("request to %s%s carried Authorization", request.host, request.path)
		}
	}
}

func testIssue979MissingRepository(t *testing.T, transport string) {
	_, environment, _ := startIssue937(t, transport, githubfake.Repository{})
	want := "packy catalog add: repository nobody/missing was not found or is not accessible; if it is private, set GH_TOKEN or GITHUB_TOKEN, or sign in with `gh auth login`; see https://github.com/yersonargotev/packy/blob/main/docs/private-catalogs.md\n"
	if out := assertIssue929RefusedRegistration(t, transport, environment, "nobody/missing", want); out != want {
		t.Fatalf("catalog add = %q, want %q", out, want)
	}
	assertIssue929RefusedRegistration(t, transport, issue929Setenv(environment, "GH_TOKEN="+issue937Token), "nobody/missing", "packy catalog add: read latest catalog release of nobody/missing: GitHub returned 404 Not Found; the token from GH_TOKEN needs read access to the repository and its contents")
}

// issue979FailureMessage runs a failing command with --json and returns the
// message of the command-failure report that leads its combined output.
func issue979FailureMessage(t *testing.T, transport string, environment []string, args ...string) string {
	t.Helper()
	out, err := runIssue929(t, transport, environment, args...)
	var report struct {
		Report string `json:"report"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if !issue929Exit(err, 1) || json.NewDecoder(strings.NewReader(out)).Decode(&report) != nil || report.Report != "command-failure" || report.Error.Code != "catalog_registration_failed" {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return report.Error.Message
}
